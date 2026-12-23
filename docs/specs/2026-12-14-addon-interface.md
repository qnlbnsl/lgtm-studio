# Add-ons: how they are written, published, installed and trusted

This document is a design, revised on 2026-12-14 after an independent review.
It was written against the code at commit `2c84b446`.
It serves the screens of [the approved add-on interface](2026-12-14-addons-home-and-fonts-ui.md) and its [Add-ons page](../../src/frontend/src/screens/addons-page.tsx).
The research behind it is in [HACS and Home Assistant](../research/addon-interface/hacs-and-home-assistant.md) and [VS Code, Grafana and Obsidian](../research/addon-interface/vscode-grafana-obsidian.md).
Anything that does not exist in the code yet is a proposal.
Claims about today's code name a file and a line.

## What changed on 2026-12-23

The Studio desktop downloads the add-on list and every Git package, and the server downloads nothing.
The desktop runs its packaged `lgtm-runner addon` command for this, so the size, link and digest checks of this document stay the same.
The server checks what the desktop sends, and it accepts a listed add-on only with the exact commit, digest and manifest of its list entry.
`LGTM_ADDONS_URL` is now a setting of the desktop.
A manifest cannot ask to run on the server any more.
Each device has one switch for community add-ons.
The switch is off on a new device, after any update or reinstallation of the desktop, and after two page loads in a row that did not become ready.
A template and a local folder count as community add-ons.
This holds in all [four deployment modes](../modes.md), because the switch and the downloads belong to the desktop.
Where the text below says that the server fetches, reads the list or runs an add-on, this section replaces it.

## What changed on 2026-12-14

The owner chose to enable bundled add-ons on first use.
This supersedes the original installation defaults in the proposal below.
See [the feature list](../features.md#add-ons-and-home) for the initial set.
In both deployment modes the Studio Model Context Protocol service starts with no callers.
The first two tools are `list_projects` and `list_agents`.
The remaining tools, external processes and voice are proposals.
The initial package format accepts declarative widgets and dashboards.

## Words used in this document

- **An add-on** is one thing a person adds to Studio, such as a widget, a command center, a voice or a bot.
- **A kind** is the add-on's type on screen: Control, Voice, Widget or Dashboard.
- **The manifest** is the file `addon.json` at the root of an add-on.
- **The index** is the file `addons.json` at a link. It lists the add-ons that a person can add.
- **A package** is the set of files of one add-on at one revision.
- **A revision** is one exact package: a Git commit, or one snapshot of a folder.
- **A contribution** is one thing an add-on adds, such as one widget. The manifest lists contributions under `provides`.
- **A view widget** is a widget described by data in the manifest. Studio's own code draws it.
- **A grant** is the set of permissions, network hosts and needs that the person approved for one revision.
- **A process** is the program of a Control add-on. It runs on one of the person's machines, beside the client.
- **Shipped** means the add-on comes with Studio, and its code is part of Studio. On screen it says "Built in".
- **MCP**, the Model Context Protocol, is a standard way for an agent to call tools.

## What the owner decided

| Date | Decision |
|---|---|
| 2026-12-14 | The word on screen is "Add-ons". The kinds are Control, Voice, Widget and Dashboard. This specification may propose more. |
| 2026-12-14 | Anything that can be modded may become an add-on. |
| 2026-12-14 | The list of add-ons is one file at a link for now, and a repository of its own later. |
| 2026-12-14 | An add-on can need another add-on. The Grok bot, a Control add-on, needs the Studio MCP server. |
| 2026-12-14 | The first run shows a recommended set. Nothing is on before the person chooses. |
| 2026-12-14 | A widget comes in Small, Medium and Large and states its sizes. A Dashboard add-on adds a command center tab to Home. |
| 2026-12-14 | Each kind has a template to start from. |
| 2026-12-14 | Add-ons can come from a folder or a Git link, and a person can start one with "New from a template". |
| 2026-12-14 | HACS, the Home Assistant Community Store, is the model to study. |
| 2026-12-14 | An add-on made in the Studio repository is built in and says "Built in" instead of "by" and a name. Every other add-on comes from the public repository [`lgtm-studio-plugins`](https://github.com/qnlbnsl/lgtm-studio-plugins), which holds the list, the templates and the form to propose an add-on. A proposal is a link to a manifest, and a maintainer reviews it before it is listed. |
| 2026-12-14 | ChatGPT Live voice is built in but not installed by default. It stays in the list people add from. |
| 2026-12-14 | An add-on that needs another add-on shows a warning triangle in the warning colour beside the words. |
| 2026-12-14 | A process runs on a client machine, not in the server. |
| 2026-12-14 | Voice shows "Coming soon" in "New from a template" until outside Voice add-ons exist. |
| 2026-12-14 | The model list's public home is the repository [`lgtm-studio-model-evals`](https://github.com/qnlbnsl/lgtm-studio-model-evals). Evaluations may later run on a person's computer and send an anonymous report of model name, task type and score, only when the person opted in. |
| 2026-11-28 | Nothing has shipped, so this design keeps no compatibility with earlier versions. |
| 2026-12-06 | Studio on a local network needs no extra hardening. Hardening findings go to the penetration-testing list. |

## What exists today

| Fact | Where |
|---|---|
| Each harness start with tools runs its own MCP server named `lgtm`, as a child of the harness. It serves only that agent. | [`tools.go`](../../src/client/internal/runner/tools.go), lines 26 to 41, and [`fixed.go`](../../src/server/internal/agentfiles/fixed.go), lines 24 to 33. |
| No MCP server answers outside callers. | The router in [`server.go`](../../src/server/internal/api/server.go), lines 989 to 1038, has no MCP path. |
| The server picks the local encrypted vault or OpenBao at start. | [`start.go`](../../src/server/internal/app/start.go), lines 370 to 388, and [`runtime.go`](../../src/server/internal/app/runtime.go), lines 65 to 73. |
| OpenBao's policy for the server lists each secret path it may use. It has no path for add-ons. | [`openbao-server-policy.hcl`](../../deploy/openbao-server-policy.hcl), lines 1 to 55. |
| Tool secrets keep their name in the database and their value in the vault. The website never receives a value. | [`agentfiles/secrets.go`](../../src/server/internal/agentfiles/secrets.go), lines 88 to 110, and [`agent_files.proto`](../../src/contracts/proto/lgtm/v1/agent_files.proto), lines 277 to 282. |
| The client gives a start's secrets to the harness as environment variables. | [`start_secrets.go`](../../src/client/internal/runner/start_secrets.go), lines 126 to 137, and [`guard_common.go`](../../src/client/internal/runner/guard_common.go), lines 356 to 360. |
| The server reads one JSON file at a link today, `LGTM_RELEASE_URL`. The link must be HTTPS or loopback HTTP. The read takes at most 10 seconds and accepts at most 64 kibibytes. Its HTTP client follows redirects without checking them again. | [`config.go`](../../src/server/internal/config/config.go), lines 271 to 287, [`status.go`](../../src/server/internal/settings/status.go), lines 106 to 134, and [`service.go`](../../src/server/internal/settings/service.go), lines 70 to 72. |
| The shipped model list is built into the server and is not fetched. | [`model_list.go`](../../src/server/internal/teams/selection/model_list.go), lines 9 to 14. |
| The server reports version `0.1.0`. | [`session.go`](../../src/server/internal/api/session.go), line 23. |
| The website keeps its preferences, including widget order, in the browser's storage. | [`lib.tsx`](../../src/frontend/src/lib.tsx), lines 294 to 303, and [`actions.ts`](../../src/frontend/src/actions.ts), line 72. |
| Home's "Needs attention" table has the columns, filters and counts that the approved interface keeps. | [`home.tsx`](../../src/frontend/src/screens/home.tsx), lines 28 to 47 and 177 to 223. |
| Requests have four kinds: question, approval, merge and failed. | [`types.ts`](../../src/frontend/src/types.ts), line 137. |
| The workflow-run watch is scoped to one project or one repository, and sends its newest 200 runs. A run has a name, a branch, a state and test counts, but repository and project as identifiers only. | [`actions.proto`](../../src/contracts/proto/lgtm/v1/actions.proto), lines 182 to 220 and 300 to 312. |
| Usage can be grouped by project, stage, account or agent, but not by repository. | [`usage.proto`](../../src/contracts/proto/lgtm/v1/usage.proto), lines 161 to 172. |
| A request record holds the question or permission. It has no pull request number, review count or merge status. | [`requests.proto`](../../src/contracts/proto/lgtm/v1/requests.proto), lines 80 to 133. |
| The website's service handlers act for the website session. | For example [`actions/service.go`](../../src/server/internal/actions/service.go), lines 635 to 638. |
| The session cookie is HTTP-only. The website sends it with every call to a real server. | [`cookie.go`](../../src/server/internal/auth/cookie.go), lines 40 to 50, and [`api.ts`](../../src/frontend/src/server/api.ts), lines 97 to 100. |
| In sample mode, the website loads the mock server's engine and serves its routes inside the page. | [`api.ts`](../../src/frontend/src/server/api.ts), lines 90 to 95, and [`engine.ts`](../../src/mock-server/src/engine.ts), line 222. |
| The server image is a static image with no shell, Git or Node.js. | [`server.Dockerfile`](../../deploy/server.Dockerfile), line 45. |
| The client's sandbox is bubblewrap on Linux and Seatbelt on macOS. Other systems have none. | [`sandbox.go`](../../src/client/internal/sandbox/sandbox.go), lines 1 to 6, and [`sandbox_other.go`](../../src/client/internal/sandbox/sandbox_other.go), lines 1 to 15. |
| The agent's launch adds its checkout, Git, tool sockets and credentials to the sandbox. | [`sandbox_launch.go`](../../src/client/internal/runner/sandbox_launch.go), lines 612 to 659. |
| The website's status dots are `working`, `waiting`, `failed`, `idle`, `stopped`, `starting` and `paused`. | [`base.css`](../../src/frontend/src/css/base.css), lines 123 to 130. |
| The terminal reads its font from `--font-mono` when it opens. | [`terminal.tsx`](../../src/frontend/src/live/terminal.tsx), lines 18 to 33. |
| Studio has one user with one password. Team is not built. | [`config.go`](../../src/server/internal/config/config.go), line 100, and [`setup.tsx`](../../src/frontend/src/screens/setup.tsx), lines 101 to 104. |

## The first release and what comes later

The first release has the two shipped add-ons, one curated index file, one activation rule for every source, view widgets, Dashboard add-ons, Home layouts saved for each person, fonts by name, adding from a folder or a public Git link, Control add-ons with a Node.js process, and templates for Widget, Dashboard and Control.
Everything else is in [Later](#later), which keeps only each item's decision and reason.

## Decisions of this design

| Decision | Reason |
|---|---|
| Studio writes the lines under "What it adds" and "What it may do". Authors name permissions only. | An author could otherwise write a line that hides a power. |
| No add-on code runs in the website's page, and first-release widgets are views that Studio draws. | Code in the page can call the server with the person's session. Every widget the screens need fits a view. |
| A process runs on a client machine, in a sandbox profile of its own, with no network and no key. | The server image has no runtime, the agent's profile grants too much, and a key a process never holds cannot leak. |
| An add-on has at most one key and no other settings. | The approved panel has one key field and no settings region. |
| Home layouts are stored on the server. | The approved interface saves a layout for each person, and the browser's storage stays on one device. |

## Activation: one rule for every source

### State

Each add-on that Studio knows has a **listing** and, once added, an **installation**.

| Field | Values | Meaning |
|---|---|---|
| Listed | yes or no | It is shipped or in the index. Listing never turns anything on. |
| Desired | off or on | What the person chose. Only a person's action changes it, except a critical removal. |
| Effective | off, on, needs a key, needs, errored, blocked | What is true now. It is derived. |
| Approved revision | a revision | The revision whose grant the person approved. |
| Staged revision | a revision or none | A newer revision waiting for approval. |

Effective state is derived in this order.

1. **Blocked** when a stored critical removal names it, or it needs a newer Studio.
2. **Off** when desired is off.
3. **Needs a key** when it has a key in its manifest and none is saved.
4. **Needs** when an add-on it needs is not effectively on, or is on at a version outside the range.
5. **Errored** when its process stopped for good, or its machine is offline.
6. **Starting** while its process has not yet sent `ready`. The built contract has no such value; see [Contract changes to make](#contract-changes-to-make).
7. **On** otherwise.

The row states of the approved interface map to these: On, Off, Needs a key, and Needs followed by a name.
Errored, Blocked and Starting are proposed visible changes.

### Preparing and confirming

Every action that can turn something on is two calls: `addAddon`, `setAddonOn` with on, and `updateAddon`.
The first call carries no `approve`.
It either completes, or returns a `Staged` plan and changes nothing.
The second call repeats the action with `approve` set to the plan's `digest`.
A source add, `addAddonFromSource`, only prepares; it returns the new id and the plan, and the person confirms with `addAddon` on that id.

The plan's **activation set** is the add-on and every add-on it needs, followed through all levels, that is not already effectively on.
Studio first resolves one compatible version for each need.
A need that is on at a version outside the range, a loop, or two incompatible ranges put an error in `errors`, and such a plan cannot be confirmed.

The first call completes with no plan only when the set is the add-on alone, every new permission is a read, and it adds no network host, process or key.
Otherwise the plan lists the set, the new permission, network and process lines, and the keys needed.
A changed `key.inject` counts as a new network line.

The server binds a digest to the signed-in session, the action, the exact revision and grant of each add-on in the set, and the machine chosen.
It refuses the digest when any of these has changed, when a removal or the Studio version now blocks a member, or after 10 minutes.
A digest is used once.
On the Add-ons page the side panel shows the plan.
In the first-run step, a small dialog shows it; that dialog is a proposed visible change.

### When a revision becomes live

The server applies the changes for one add-on one at a time.
Turning off or removing it cancels any pending switch and invalidates its digests.

1. Confirmation records the approved revision and grant of each member.
2. A view or shipped add-on is live at once.
3. For a process, the client starts the new revision beside the old one, in its own profile and with a new session. The new revision is live when it sends `ready`. The client then stops the old process and the server ends the old session.
4. If the new process does not send `ready` within 30 seconds, it is stopped, the old revision keeps running, and the panel shows the reason.
5. The server publishes the new state only after the switch, so the website never shows a revision that is not running.

### Actions

| Action | Result |
|---|---|
| A fresh server starts. | The Studio MCP server is installed with desired off. Nothing else is installed. ChatGPT Live voice is built in and listed, and a person adds it like any listed add-on. |
| The index is read, or its recommended set changes. | Listings change. No desired state changes. |
| Add, from any source. | Prepare and confirm as above. Every member is installed with desired on. |
| Turn on. | As Add, for an installed add-on. |
| Save key. | The key is stored and desired does not change. In the first-run step, "Save key" then calls `setAddonOn` with on, which may return a plan. |
| Cancel, under the key field. | Desired becomes off. Nothing is deleted. |
| Turn off. | Desired becomes off. Its process stops. Every session and token it holds ends. Its dependents show "Needs". |
| Remove. | The installation, its key, its data folder and its places on Home are deleted. Its dependents show "Needs". |
| "New from a template". | A folder add-on is installed with desired off. |
| A new revision arrives: an update, or "Refresh" of a folder. | The revision is checked and staged. If its grant adds nothing, it goes live as above. Otherwise the panel says "Update and allow", and the approved revision keeps running. |
| A staged revision fails the check. | It is dropped. The approved revision keeps running, and the panel shows the errors. |
| The index marks the add-on removed. | Updates stop. The panel shows the reason. |
| The index marks it critical. | The server stores the block on the installation. Desired becomes off and effective becomes blocked. Only a newer good copy of the index that no longer lists it clears the block; a stale, missing or disabled index keeps it. |

A person may remove any placed widget from any command center at any time, whatever the add-on's state.

## The manifest, `addon.json`

### Top-level fields

| Field | Type | Required | Rule |
|---|---|---|---|
| `schema` | number | yes | `1`. |
| `id` | text | yes | Lower-case letters, digits and single dashes, 3 to 48 characters. `studio` and ids starting with `studio-` are reserved for shipped add-ons. |
| `name` | text | yes | 1 to 40 characters. |
| `kind` | text | yes | `control`, `voice`, `widget` or `dashboard`. In schema 1, `voice` is allowed only for shipped add-ons, and the checker and the server refuse any other. |
| `version` | text | yes | A semantic version, such as `2.0.1`. |
| `line` | text | yes | One sentence of at most 90 characters. |
| `by` | text | yes | The author, 1 to 40 characters. Shipped add-ons say `LGTM Studio`, and the website shows "Built in" for them. |
| `studio` | text | yes | A range of Studio versions, such as `>=0.1.0`. |
| `license` | text | for the index | A licence identifier, such as `MIT`. |
| `links` | object | no | `home`, `issues` and `source`, each an HTTPS link. |
| `needs` | list | no | At most 8 entries of `{ "id", "version"? }`. `version` is a range. |
| `may` | list | yes | Permission names from [the vocabulary](#permissions-and-their-words). May be empty. |
| `network` | list | no | At most 4 entries of `{ "host", "sends", "to" }`. Allowed for `control` and shipped add-ons only. |
| `key` | object | no | See [Keys](#keys). |
| `run` | object | for processes and shipped code | See [Processes](#processes). |
| `provides` | object | yes | At least one contribution. |

Unknown fields are errors in every object.

### Contributions

`provides` holds only lists.
Each list is optional, and the kind decides which lists are allowed.

| List | Kind | Entry fields | Generated "What it adds" line |
|---|---|---|---|
| `centers` | dashboard | `id`, `name`, `scope`, `widgets` | The command center "{name}" on Home. |
| `widgets` | widget, dashboard | `id`, `name`, `sizes`, `size`, `view` | The widget "{name}". Several join: The widgets "A" and "B". |
| `composer` | voice, shipped only | `id`, `does` (`dictate` or `talk`), `speaks` (true or false, false by default) | A dictation button in the composer, or A microphone button in the composer. With `speaks`: Spoken answers from a project lead. |
| `bots` | control | `id`, `name`, `line` | The bot's own `line`. |
| `services` | control, shipped only | `id`, `type` (`mcp`), `tools` | An MCP server with {n} tools. An address and a token for each agent you allow. |

Lines are generated in the order of this table, so a Dashboard's command center comes first.
The "Adds" column of the table shows the first line.

A widget entry:

| Field | Rule |
|---|---|
| `id` | Unique in the add-on. Elsewhere the widget's key is `<add-on id>/<widget id>`. |
| `name` | 1 to 32 characters. |
| `sizes` | One to three of `S`, `M`, `L`, without repeats. |
| `size` | One of `sizes`. |
| `view` | See [View widgets](#view-widgets). |

A command center entry:

| Field | Rule |
|---|---|
| `id` | Unique in the add-on. Its key is `<add-on id>/<center id>`. |
| `name` | 1 to 24 characters. |
| `scope` | Optional `{ "kinds": [...] }`, request kinds that its widgets show. The person chooses repositories. |
| `widgets` | 1 to 12 placements of `{ "widget", "size" }`. A widget is a key of this add-on without its prefix, a Studio widget such as `studio/needs-attention`, or a widget of an add-on that this one needs. The size must be offered by the widget. |

An add-on holds at most 8 widgets and 4 command centers.

## Permissions and their words

An author names permissions.
The website shows the words from its own text file.
All read permissions of one add-on join into one line, in the order of this table, as in "Read projects, sprints and requests".

| Permission | Words | Allows |
|---|---|---|
| `projects.read` | Read projects | The `projects` collection, and `list_projects`. |
| `sprints.read` | Read sprints | The `sprints` collection, and `list_sprints`. |
| `tasks.read` | Read tasks | The `tasks` collection, and `list_tasks`. |
| `requests.read` | Read requests | The `requests` collection, and `list_requests`. |
| `agents.read` | Read agents | The `agents` collection, and `list_agents`. |
| `runs.read` | Read workflow runs | The `runs` collection, and `list_runs`. |
| `usage.read` | Read usage figures | The `usage` collection, and `get_usage`. |
| `requests.answer` | Answer requests on your behalf | `answer_request`. |
| `agents.message` | Send messages to agents in your name | `send_message`. |
| `agents.control` | Stop and resume agents | `stop_agent` and `resume_agent`. |
| `tasks.write` | Add tasks to sprints | `add_task`. |
| `runs.start` | Start workflow runs | `start_run`. |
| `microphone` | Hear the microphone while you hold the button | Audio from Studio's button. Shipped Voice add-ons only. |
| `conversation.read` | Read the conversation it speaks in | The thread where its button was pressed. Shipped Voice add-ons only. |

Studio adds two lines that no author writes.

| Condition | Words |
|---|---|
| Each entry of `network` | Send {sends} to {to}, with "with your key" when the host is the key's host. |
| A process | Run its own program on {machine}. |

The mock says "Start and stop agents".
Studio can resume a stopped agent but has no call to start a new one from outside, so the words change to "Stop and resume agents".
That is a proposed visible change.

## Data for widgets

### Studio's own widgets

Studio's widgets are typed parts of the website, not views.

| Key | Sizes | Draws from |
|---|---|---|
| `studio/needs-attention` | M, L | Today's table, with its columns, age rule, search, counts, filters, Project and "Show answered" ([`home.tsx`](../../src/frontend/src/screens/home.tsx), lines 28 to 47 and 177 to 223). |
| `studio/waiting-on-you` | S, M, L | Agents whose state is `waiting`. |
| `studio/coming-up` | S, M, L | Account limit resets that the usage watch reports. The mock's forecasts, such as "Full run on dev finishes in 12 min", are sample-only. |
| `studio/working-now` | S, M, L | Agents whose state is `working`. |
| `studio/usage` | S, M, L | Today's usage figures. |

### Collections

A view reads one collection.
Each collection is a projection: a fixed list of fields that the website builds from data it already has.
Each row keeps its repository and project identifiers internally, and the website joins names only for display, so a view never sees an identifier and a shared name never merges two rows.

| Collection | Fields | Built from |
|---|---|---|
| `requests` | `title`, `kind` (`question`, `approval`, `merge`, `failed`), `repository`, `project`, `agent`, `asked`, `answered` | The website's open and answered requests, as Home uses them. |
| `agents` | `name`, `role`, `state`, `project` | The website's agents. `state` uses the dot names. |
| `projects` | `name`, `repository`, `stage` | The website's projects. |
| `sprints` | `name`, `project`, `phase` | The website's sprints. |
| `tasks` | `title`, `project`, `sprint`, `state` | The website's tasks. |
| `runs` | `name`, `repository`, `project`, `branch`, `state` (`queued`, `running`, `passed`, `failed`, `cancelled`, `errored`, `skipped`), `started`, `ended`, `passed_tests`, `failed_tests` | One run watch for each repository on this server, newest 200 each. Every run has a repository, so these watches cover project runs too ([`actions.proto`](../../src/contracts/proto/lgtm/v1/actions.proto), lines 300 to 312). |
| `usage` | `group`, `tokens`, `cost` | `GetUsage` for the past 7 days, grouped by `project`, `account`, `agent` or `stage`, as the view names in `group_by` ([`usage.proto`](../../src/contracts/proto/lgtm/v1/usage.proto), lines 161 to 172). |

A command center's scope filters by repository identifier.
`requests`, `projects` and `runs` carry a repository; `agents`, `sprints` and `tasks` take their project's repository; a request with no project keeps its own repository.
`usage` in a scoped center counts only projects of those repositories; when that cannot be grouped as the view asks, the widget shows "All repositories" beside its title.
`requests` is also filtered by the scope's kinds.
A missing time, such as `ended` of a running run, shows empty and sorts last.
Studio's own "Needs attention" keeps today's data source and takes the scope as an input.

### Sample-only widgets

These widgets of the mock have no data in Studio today.
They exist only in the sample fixtures, marked `sampleOnly`, until their data exists.
No call is invented for them.

| Widget | Missing data |
|---|---|
| Pull requests, from Release watch | Pull request numbers, reviews and merge status. |
| Spend by repository | Usage grouped by repository. |
| Limit alarms | A forecast of when a limit is reached. |
| Since yesterday, from Standup digest, and Night shift | Commits across checkouts, joined to projects. |
| Review heatmap | Reviews bucketed by team and time. |
| Sprint burndown | The history of tasks left in each sprint. |
| HTTP control API | A contribution type for an HTTP interface. |
| The forecasts in Coming up | Forecasts of runs and limits. |

### View widgets

| Field | Rule |
|---|---|
| `from` | One collection. The add-on's `may` must grant it. |
| `where` | At most 8 conditions `[field, operator, value]`. Operators: `=`, `!=`, `in`, `<`, `>`, `within` and `older`. `within` and `older` take `1h`, `24h` or `7d`: a time newer, or older, than that span before now. |
| `sort` | At most 2 entries `[field, "asc" or "desc"]`. |
| `group_by` | For `usage` only: `project`, `account`, `agent` or `stage`. |
| `tone` | Optional `{ "field", "map" }` from values to `working`, `waiting`, `failed`, `idle`, `stopped`, `starting` or `paused`, the existing dots. |
| `S`, `M`, `L` | Exactly one drawing for each offered size, and none for a size not offered. |

| Drawing | Fields |
|---|---|
| `figure` | `count`, a list of extra conditions, empty to count every row, or `sum`, a field; and `line`, at most 40 characters. |
| `list` | `text` and `end`, each a template; `limit`, 1 to 20, default 5. |
| `table` | `columns`, 1 to 6 entries of `{ "title", "value", "align"? }`. `align` is `start` by default, or `end`. The person can sort by a column. |
| `bars` | `label` and `value` fields, and `limit`, 1 to 12. |

A template such as `"{name} · {branch}"` names fields in braces.
A time field shows as an age, such as "12 min ago".
A view cannot run code or reach the network.

## Home: command centers

Every command center is a record on the server for the signed-in person.

| Field | Meaning |
|---|---|
| `key` | `default`, `<add-on id>/<center id>`, or `own/<random id>` for one the person made. |
| `name` and `by` | The tab's label. `by` is the add-on's `by`, "you", or empty for Default. |
| `origin` | `studio`, `addon` or `person`. |
| `shown` | Whether its tab is on Home. A Dashboard's tab is shown while the add-on is effectively on. |
| `scope` | Repository identifiers, empty for all; and request kinds, empty for every kind. |
| `placements` | The ordered widgets, each with a key and a size. |
| `seeded` | Whether the first layout has been written. |

The first time a tab is shown, the server writes its seed.
Default's seed is `studio/needs-attention` at Large, `studio/waiting-on-you` at Medium and `studio/coming-up` at Medium.
A Dashboard's seed is its `widgets` and `scope`.
After the seed, the person's arrangement wins.

On an update, a placement whose widget no longer exists leaves the grid, and a size no longer offered becomes the nearest offered size.
A widget new in the update is not placed on its own; it appears in the "Widgets" panel.
Turning a Dashboard off hides its tab and keeps its placements.
Removing it deletes them.

"Recent repositories" and their "Resume chat" stay as on Home today; they are not widgets.
"Change scope" edits the scope above.

The mock's Release watch also shows "Spend by repository".
That placement is the person's own addition in the sample, not part of the add-on's seed.

## Control: the Studio MCP server and its authority

### The endpoint

The Studio MCP server is shipped.
When it is effectively on, the server answers MCP at `/mcp` on the website's address, over HTTP.

- A call must carry `Authorization: Bearer <token>`. A cookie never authenticates a call.
- A call that carries an `Origin` header is refused, unless that origin is on a list the person set. MCP clients outside a browser send none. The MCP specification asks servers to check `Origin` ([source](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#security-warning)).
- Tokens are random, shown once, and stored as a hash.

### Who calls, and with what authority

| Caller | How it authenticates | Its authority on each call |
|---|---|---|
| An add-on's process | Its session on the client's socket, bound to the add-on, its approved revision and the process instance. The client forwards each call to the server with that identity. The process never holds a token. | The tool's permission must be in the approved grant and in the current manifest, and the add-on, the Studio MCP server and everything it needs must be effectively on. |
| An outside agent | A token from the "Callers" list. | The tool's permission must be in the token's chosen permissions, and the Studio MCP server must be effectively on. A token may be limited to chosen projects. |

The server checks this on every list of tools and every call.
Turning off or removing the add-on, or turning off the Studio MCP server or anything the add-on needs, ends that authority at once.
A new approved revision ends the old process's session.

Scope follows these rules.

- A token's permissions are chosen from the Studio MCP server's own `may`, and at least one is required. It has no default.
- A token with no project identifiers reaches every project, now and later, and the "Callers" list says "All projects".
- A token limited to projects reaches only their rows. Requests and runs that belong to a repository but no project, and usage grouped other than by project, need "All projects".
- A process has the scope "All projects", because Studio has one user.
- `list_tools` shows only the tools the caller's permissions allow. A tool whose target falls outside the scope answers as if the target did not exist.
- Turning the Studio MCP server off suspends every token: calls are refused and the list shows "Suspended". Turning it on resumes them. Only "Revoke" deletes a token.

The tools call the server's services with an explicit caller identity.
Today those handlers act for the website session, so each tool needs an internal entry that takes the caller instead.

### The tools

| Tool | Arguments | Permission | Target check |
|---|---|---|---|
| `list_projects` | none | `projects.read` | Projects in the caller's scope. |
| `list_sprints` | `project` | `sprints.read` | The project is in scope. |
| `list_tasks` | `project`, optional `sprint` | `tasks.read` | The project is in scope. |
| `list_requests` | optional `project`, optional `kind` | `requests.read` | Requests of projects in scope. |
| `answer_request` | `request`, `answer` | `requests.answer` | The request is open, in scope, and of a kind that takes this answer. |
| `list_agents` | optional `project` | `agents.read` | Agents of projects in scope. |
| `send_message` | `agent`, `text` | `agents.message` | The agent is in scope and takes messages. |
| `stop_agent` | `agent` | `agents.control` | The agent is in scope and running. |
| `resume_agent` | `agent` | `agents.control` | The agent is in scope and stopped. |
| `add_task` | `project`, `sprint`, `title`, `brief` | `tasks.write` | The sprint belongs to the project, which is in scope. |
| `list_runs` | `project` or `repository` | `runs.read` | In scope. At most the newest 200. |
| `start_run` | `repository`, `workflow`, `branch` | `runs.start` | The repository is in scope, and the workflow is approved to run there. |
| `get_usage` | `group_by`, `days` from 1 to 31 | `usage.read` | Totals of projects in scope. |

There are 13 tools.
The mock says 14 in its sample text.
There is no `read_thread`, because a thread needs a scope that no outside caller has yet.

## Processes

### The boundary

A process is a Node.js program of a Control add-on.
The client starts it in an **add-on profile**, built from the sandbox's parts.
It does not reuse the agent's launch, which adds checkouts, Git, tool sockets and credentials ([`sandbox_launch.go`](../../src/client/internal/runner/sandbox_launch.go), lines 612 to 659).

| The process gets | The process does not get |
|---|---|
| Its package, read-only. | Repositories, checkouts or Git. |
| Its own data folder, writable, which is also its home and temporary folder. | The person's home folder or other add-ons. |
| The Node.js runtime, read-only. | Any network. On Linux it has a network namespace of its own; on macOS the profile denies network use. |
| One socket to the client. | Its key. |
| A fresh environment with only the variables below. | Any inherited variable. |

The profile fails closed.
A machine without a working sandbox does not start the process, and the add-on shows "Errored".
Processes run on Linux and macOS only, because Studio has no sandbox on other systems.

| Variable | Holds |
|---|---|
| `PATH` | The runtime's folder only. |
| `HOME` and `TMPDIR` | The data folder. |
| `LGTM_ADDON_ID`, `LGTM_ADDON_VERSION` | Its identity. |
| `LGTM_ADDON_SOCKET`, `LGTM_ADDON_TICKET` | The client's socket, and a ticket to exchange once for a session on it. |

The `run` object of a manifest:

| Field | Rule |
|---|---|
| `where` | `machine`, or `server` for shipped add-ons only. |
| `node` | For `machine`: a range of Node.js versions, such as `>=22`. |
| `entry` | For `machine`: one bundled JavaScript file inside the package, such as `process/main.js`. Nothing is installed at add time. |

### What a process says

The process speaks JSON-RPC 2.0, one message per line, on the socket.
The session accepts only these methods.

| Method | Direction | Meaning |
|---|---|---|
| `ready` | to Studio | It runs. |
| `status` | to Studio | One line of at most 120 characters, such as "Waiting for requests". |
| `log` | to Studio | A line for its log, which the client keeps, 200 lines at most. |
| `mcp.call` | to Studio | A Studio MCP tool call, checked as above. |
| `http.request` | to Studio | An outside request, sent by the client's broker under the rules below. |
| `stop` | to the process | Finish within 5 seconds. |

The broker is trusted code in the client, with a fresh HTTP client that holds no cookies.
It checks every request against the running instance and its approved grant, and refuses it after the process stops or its revision changes.

| Part | Rule |
|---|---|
| Destination | `https://` and a host equal to a `network` entry, on port 443. No user name, password or fragment. |
| Address | Resolved when connecting. A loopback, private, link-local or multicast address is refused. |
| Method | `GET`, `POST`, `PUT`, `PATCH` or `DELETE`. |
| Path and query | Any, at most 2,048 characters. |
| Headers from the process | Only `Accept`, `Content-Type` and `Idempotency-Key`. The broker sets every other header. |
| The key | Added by the broker as `key.inject` says, only for the `inject` host. |
| Redirects | Never followed. A redirect returns as its status. |
| Request body | At most 1 mebibyte. |
| Answer to the process | The status, the `Content-Type` and the body, at most 8 mebibytes, after the broker removes any text equal to the key. No other header. |
| Time | At most 60 seconds. |

The client also removes any text equal to the key from status and log lines.
The panel shows status lines and fixed sentences, such as "Stopped with code 1".
The log is shown only for add-ons the person made, from a folder or a template.

A process that exits is started again after 5 seconds, then after 30 seconds.
A third exit within 10 minutes leaves it stopped, and the add-on shows "Errored".

## Keys

A key is write-only from the browser to the place it is used.

| Field of `key` | Rule |
|---|---|
| `label` | The field's label, such as "xAI API key". |
| `vendor` | Who issues it, such as "xAI". |
| `get` | Optional HTTPS link to where a person makes one. |
| `pattern` | Optional regular expression that the key must match. |
| `inject` | For processes: `{ "host", "header", "format" }`, such as `api.x.ai`, `Authorization` and `Bearer {key}`. The host must be in `network`. |

1. The website sends the key once, in `saveAddonKey`, and clears the field.
2. The server checks `pattern` and writes the value to a new vault path, `addons/<id>/key/<random>`. The OpenBao policy gains `addons/*`, and the local vault uses the same names.
3. In one database transaction, the server points the installation at the new path and queues the old path, if any, for deletion. If the transaction fails, the server deletes the new path and the old key stays in use.
4. `removeAddonKey` and Remove first end the process's use of the key, then clear the pointer and queue the path in one transaction.
5. A worker deletes each queued path and removes it from the queue only after the vault confirms. It retries at start and every hour. A path is never reused, so a reinstall cannot meet an old value.
6. The website receives only whether a key exists and, for a key of at least 20 characters, its last four characters.
7. A shipped add-on reads the key inside the server. A process never receives it; the broker fetches it for each request to the `inject` host.
8. The value exists only in the browser's field, the save call, the vault, the broker's memory for one request, and the outside request it was made for.

## Voice

The first release has one Voice add-on: the shipped ChatGPT Live voice, which contributes `talk`.
The checker and the server refuse any other Voice add-on, so the sample's Local dictation is sample-only.

| Step | Rule |
|---|---|
| Where the button shows | In the composer of a conversation with a lead, while the add-on is effectively on. |
| Recording | Studio's own code records while the person holds the button. |
| Transport | The website streams audio to the server over a WebSocket on the website's address, which checks the session and the origin. |
| `talk` | On release, the transcript is sent as the person's message in that conversation. An empty transcript sends nothing. |
| `speaks` | The lead's next answer in that conversation is sent to the provider and played. Pressing the button again stops playback. |
| Checks | The server checks that the person may send in that conversation, as it does for a typed message. |

ChatGPT Live voice therefore sends the person's speech and the lead's answers to OpenAI.
Its network line says both.

## Fonts

The first release has fonts by name, as the approved interface describes.
The setting is a preference of the device, kept in the browser's storage, because installed fonts differ between devices.
The chosen name leads `--font-mono`, and JetBrains Mono follows.
Open terminals take the new font, size and ligature setting without reopening, and the preview shows the same.
The interface font is Inter or the system font only.
"Add a font file" stays drawn and disabled, as the approved interface leaves it.

## The index, `addons.json`

### Its shape

```json
{
  "schema": 1, "generated": "2026-12-14T09:00:00Z", "recommended": ["queue-age"],
  "addons": [
    {
      "source": "https://github.com/example/lgtm-queue-age", "tag": "v1.0.0",
      "commit": "4f0c2d1e9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d",
      "sha256": "3a7bd3e2360a3d29eea436fcfb7e44c735d117c42d1c1835420b6b9942dd4f1b", "published": "2026-12-10",
      "manifest": {
        "schema": 1, "id": "queue-age", "name": "Queue age", "kind": "widget", "version": "1.0.0",
        "line": "Requests older than an hour, oldest first.", "by": "example", "studio": ">=0.1.0",
        "license": "MIT", "may": ["requests.read"],
        "provides": {
          "widgets": [
            {
              "id": "old", "name": "Queue age", "sizes": ["S", "M"], "size": "M",
              "view": {
                "from": "requests", "where": [["answered", "=", false], ["asked", "older", "1h"]],
                "sort": [["asked", "asc"]], "S": {"figure": {"count": [], "line": "older than an hour"}},
                "M": {"list": {"text": "{title}", "end": "{asked}"}}
              }
            }
          ]
        }
      }
    }
  ],
  "removed": [{"id": "old-widget", "level": "removed", "reason": "The author archived it.", "since": "2026-12-01"}]
}
```

| Field | Rule |
|---|---|
| `schema` | `1`. |
| `generated` | When the file was made. |
| `recommended` | Ordered ids, each in `addons`, at most 12. Shipped ids are not allowed, because the index never lists shipped add-ons. With no eligible id, or no current copy, "Recommended" shows the first six of "All". |
| `addons[]` | Ids are unique and never a shipped id. |
| `source` | An HTTPS Git link. |
| `tag` | `v` followed by the manifest's `version`. This form is Studio's own choice. |
| `commit` | The 40-character commit the tag named when the index was made. Studio installs the commit. |
| `sha256` | The package digest, defined below. |
| `published` | The date of the release, for the panel. |
| `manifest` | The whole `addon.json` of that commit. |
| `removed[]` | `id`, `level` (`removed` or `critical`), `reason`, `since`. Taken from HACS, with Studio's own effects ([source](https://contributors.home-assistant.io/marketplace/how-it-works)). |

### Reading it

The server reads the link in `LGTM_ADDONS_URL`, with the same address rule as `LGTM_RELEASE_URL`.
Each redirect is checked against the same rule, and at most 3 are followed.
An empty value uses the default link, `https://raw.githubusercontent.com/qnlbnsl/lgtm-studio-plugins/main/addons.json`, and `off` turns the index off.
The server reads it at start, on "Check for updates" and once a day.
It waits at most 10 seconds and accepts at most 8 mebibytes.
It keeps the last good copy, and the website sees whether the copy is current, stale or missing.
With `off` or no copy, only shipped and installed add-ons are listed, and installed ones keep working.

## Sources, packages and updates

### One route for every package

Every add, update and refresh goes through the same steps.

1. **Fetch.** From the index: the pinned commit. From a Git link: the newest tag in the form `v` plus a version, or the default branch's newest commit if there is no tag. From a folder: the client reads the folder on the chosen machine.
2. **Read safely.** Paths must be relative, without `..`, and without symbolic links. Two paths that differ only in letter case are refused. The reader stops at 2,000 files or 50 mebibytes.
3. **Digest.** The package digest is SHA-256 over the files sorted by the bytes of their paths. Each file adds its path in UTF-8 with `/` separators, a zero byte, its size in decimal, a zero byte and the lower-case hexadecimal SHA-256 of its bytes. The folder `.git` is left out. Unit D1 publishes a fixture package and its digest.
4. **Match.** From the index, the digest must equal `sha256`, and the package's `addon.json` must equal the index's `manifest` as parsed JSON values, ignoring key order and white space.
5. **Check.** The checker runs. See [Errors](#errors).
6. **Stage.** The revision goes through [activation](#activation-one-rule-for-every-source).

The server fetches Git over HTTPS with a Git library in the server, because the image has no Git program.
An id that is already installed from another source is refused.
Two add-ons that need incompatible versions of the same add-on cannot both be on; the second one's sheet shows the conflict.

### Updates

"Check for updates" reads the index again and asks every Git link for its tags.
A newer version shows in the row and the panel.
A Git link without tags offers a newer commit only when its `version` is higher.

| Case | What the panel shows |
|---|---|
| The grant does not grow. | "Update to 2.1.0", with the newest section of `CHANGELOG.md`, read at fetch, at most 2,000 characters. |
| The grant grows. | "Update and allow", with only the new lines. |
| It needs a newer Studio. | "2.1.0 needs Studio 1.1.0". |
| It is removed in the index. | The reason. |

A folder add-on shows "Refresh" instead.

## Templates

"New from a template" asks for a name, a machine and a folder.
The client writes the template there, and Studio installs it with desired off and "By" set to you.
Templates live in [`lgtm-studio-plugins`](https://github.com/qnlbnsl/lgtm-studio-plugins/tree/main/templates), by the owner's decision of 2026-12-14. Widget and Dashboard are there; Control waits for the process runtime.

Every template holds `addon.json`, `README.md`, `LICENSE` with the MIT licence, `CHANGELOG.md`, and a GitHub Actions workflow that runs the checker.

| Template | Other files | Edit first | Works without edits |
|---|---|---|---|
| Widget | None. The view is in `addon.json`. | The `view`: `from`, `where`, and the Medium list's `text`. | It draws open requests at Small and Medium. |
| Dashboard | None. Two view widgets and one center are in `addon.json`. | The center's `name` and `widgets`. | Its tab shows Needs attention and its two widgets. |
| Control | `process/main.ts`, `process/instructions.md`, `package.json` with a build into `process/main.js`, and `process/main.js` already built. `needs` names `studio-mcp`. | `process/instructions.md`, then the loop in `process/main.ts`. | It lists open requests through the Studio MCP server and reports their count as its status. It needs no key. |

The menu shows Voice as "Coming soon" until outside Voice add-ons exist.
The owner approved this on 2026-12-14.

## Local development and errors

### A folder

1. On the Add-ons page, choose "Add from a folder or Git link", then a machine and a folder on it.
2. The client reads the folder, and the package goes through the route above.
3. After a change, the person chooses "Refresh" in the panel.

The folder lives on a machine with a client, because the server may be elsewhere.

### The checker

One checker, a Go package, runs in four places: `lgtm-client addon check <folder>`, the template's workflow, the server before staging, and the index's own check.
It checks the schema first and then rules that need context: the needs graph, the Studio version, the tag, and the files.
Machine and process errors come from the client at run time, not from the checker.

### Errors

The checker's errors name the file and the field.
The panel's "Details" shows them, and the command prints one per line.
These are examples; the checker unit writes one for each rule.

| Error | When |
|---|---|
| `addon.json`, line 4: the text is not valid JSON. | A parse error. |
| `provides.widgets` is not allowed for a control add-on. | A list the kind does not allow. |
| The widget "runs" starts at Large, which it does not offer. | `size` not in `sizes`. |
| The widget "runs" has no drawing for Medium. | An offered size without a drawing. |
| The widget "runs" reads `runs`, which `may` does not grant. | An ungranted collection. |
| `needs` names `studio-mcpp`, which is not listed or installed. | Unknown need. |
| `needs` makes a loop: grok-bot, studio-mcp, grok-bot. | A loop. |
| The tag `v2.0.2` does not match version 2.0.1. | Tag and version differ. |
| `key.inject.host` is not in `network`. | An inject host that is not declared. |
| `process/../x` leaves the package. | An unsafe path. |

At run time the panel shows these fixed sentences.

| Sentence | When |
|---|---|
| Buildbox is offline. | The chosen machine is not connected. |
| Node.js 22 or newer is not installed on Buildbox. | Runtime missing. |
| Buildbox has no sandbox. | The sandbox does not work there. |
| It stopped with code 1. | An exit. |
| It stopped three times in 10 minutes. | Restarts ran out. |

## Deployment modes

| Subject | Single node local | Multi node local | Single node remote | Multi node remote |
|---|---|---|---|---|
| The index | The server needs the internet. Offline, shipped and installed add-ons stay. | Same. | The hosted server reads it. | Same. |
| A process | On the one machine. | On a machine the person picks. | On the person's machine. When it sleeps, the add-on shows "Errored". | On a machine the person picks. |
| A folder add-on | A folder on this computer. | On any client's machine. | On the person's machine. | On any client's machine. |
| `/mcp` for outside agents | Loopback only. | The local network address. | The public address. | The public address. |
| Widgets and fonts | In the browser, the same in every mode. | Same. | Same. | Same. |

The isolation rules are the same in every mode.

## The five worked cases

These pass the schema and the checker.
Shipped add-ons carry Studio's version.

### Studio MCP server, Control, shipped

```json
{
  "schema": 1, "id": "studio-mcp", "name": "Studio MCP server", "kind": "control", "version": "0.1.0",
  "line": "Lets other agents read and drive Studio.", "by": "LGTM Studio", "studio": ">=0.1.0",
  "may": [
    "projects.read", "sprints.read", "tasks.read", "requests.read", "agents.read", "runs.read", "usage.read",
    "requests.answer", "agents.message", "agents.control", "tasks.write", "runs.start"
  ],
  "run": {"where": "server"},
  "provides": {
    "services": [
      {
        "id": "mcp", "type": "mcp",
        "tools": [
          "list_projects", "list_sprints", "list_tasks", "list_requests", "answer_request", "list_agents",
          "send_message", "stop_agent", "resume_agent", "add_task", "list_runs", "start_run", "get_usage"
        ]
      }
    ]
  }
}
```

### ChatGPT Live voice, Voice, shipped, needs a key

```json
{
  "schema": 1, "id": "studio-chatgpt-voice", "name": "ChatGPT Live voice", "kind": "voice", "version": "0.1.0",
  "line": "Talk to a lead and hear its answers.", "by": "LGTM Studio", "studio": ">=0.1.0",
  "may": ["microphone", "conversation.read", "agents.message"],
  "network": [{"host": "api.openai.com", "sends": "your speech and the lead's answers", "to": "OpenAI"}],
  "key": {
    "label": "OpenAI API key", "vendor": "OpenAI", "get": "https://platform.openai.com/api-keys",
    "pattern": "^sk-"
  },
  "run": {"where": "server"}, "provides": {"composer": [{"id": "talk", "does": "talk", "speaks": true}]}
}
```

### Grok bot, Control, needs a key and the Studio MCP server

```json
{
  "schema": 1, "id": "grok-bot", "name": "Grok bot", "kind": "control", "version": "0.6.0",
  "line": "Lets a Grok bot automate Studio.", "by": "anneli-voss", "studio": ">=0.1.0", "license": "MIT",
  "links": {"source": "https://github.com/anneli-voss/lgtm-grok-bot"},
  "needs": [{"id": "studio-mcp", "version": ">=0.1.0"}],
  "may": ["projects.read", "sprints.read", "requests.read", "requests.answer", "agents.control"],
  "network": [{"host": "api.x.ai", "sends": "requests and project names", "to": "xAI"}],
  "key": {
    "label": "xAI API key", "vendor": "xAI", "get": "https://console.x.ai",
    "inject": {"host": "api.x.ai", "header": "Authorization", "format": "Bearer {key}"}
  },
  "run": {"where": "machine", "node": ">=22", "entry": "process/main.js"},
  "provides": {"bots": [{"id": "grok", "name": "Grok bot", "line": "A way for a Grok bot to drive Studio."}]}
}
```

Its fixture package holds `addon.json`, `README.md`, `LICENSE` and a bundled `process/main.js`.
The bot runs its tool loop through `http.request` to xAI and `mcp.call` to Studio, so xAI never calls Studio.

### CI runs, Widget

```json
{
  "schema": 1, "id": "ci-runs", "name": "CI runs", "kind": "widget", "version": "2.0.1",
  "line": "The latest workflow runs across repositories.", "by": "mira-okafor", "studio": ">=0.1.0",
  "license": "MIT", "may": ["runs.read"],
  "provides": {
    "widgets": [
      {
        "id": "runs", "name": "CI runs", "sizes": ["S", "M", "L"], "size": "M",
        "view": {
          "from": "runs", "where": [["started", "within", "7d"]], "sort": [["started", "desc"]],
          "tone": {"field": "state", "map": {"passed": "idle", "failed": "failed", "running": "working"}},
          "S": {"figure": {"count": [["state", "=", "failed"]], "line": "failed this week"}},
          "M": {"list": {"text": "{name} · {branch}", "end": "{state}"}},
          "L": {
            "table": {
              "columns": [
                {"title": "Workflow", "value": "{name}"},
                {"title": "Repository", "value": "{repository}"},
                {"title": "Branch", "value": "{branch}"},
                {"title": "Failed tests", "value": "{failed_tests}", "align": "end"},
                {"title": "Started", "value": "{started}", "align": "end"}
              ]
            }
          }
        }
      }
    ]
  }
}
```

### Release watch, Dashboard

The mock's "Pull requests" widget is sample-only.
This manifest uses merge requests, which Studio has.

```json
{
  "schema": 1, "id": "release-watch", "name": "Release watch", "kind": "dashboard", "version": "1.3.0",
  "line": "A command center for release week.", "by": "tomas-lind", "studio": ">=0.1.0", "license": "MIT",
  "may": ["requests.read", "runs.read"],
  "provides": {
    "centers": [
      {
        "id": "release", "name": "Release watch", "scope": {"kinds": ["merge", "failed"]},
        "widgets": [
          {"widget": "studio/needs-attention", "size": "L"},
          {"widget": "failed-runs", "size": "M"},
          {"widget": "merges", "size": "M"}
        ]
      }
    ],
    "widgets": [
      {
        "id": "failed-runs", "name": "Failed runs", "sizes": ["S", "M", "L"], "size": "M",
        "view": {
          "from": "runs", "where": [["state", "in", ["failed", "running"]]], "sort": [["started", "desc"]],
          "tone": {"field": "state", "map": {"failed": "failed", "running": "working"}},
          "S": {"figure": {"count": [["state", "=", "failed"]], "line": "failed runs"}},
          "M": {"list": {"text": "{name} · {repository} · {branch}", "end": "{started}"}},
          "L": {"list": {"limit": 20, "text": "{name} · {repository} · {branch}", "end": "{started}"}}
        }
      },
      {
        "id": "merges", "name": "Merge requests", "sizes": ["S", "M", "L"], "size": "M",
        "view": {
          "from": "requests", "where": [["kind", "=", "merge"], ["answered", "=", false]],
          "sort": [["asked", "asc"]], "S": {"figure": {"count": [], "line": "merges waiting"}},
          "M": {"list": {"text": "{title}", "end": "{asked}"}},
          "L": {
            "table": {
              "columns": [
                {"title": "Merge", "value": "{title}"},
                {"title": "Repository", "value": "{repository}"},
                {"title": "Waiting", "value": "{asked}", "align": "end"}
              ]
            }
          }
        }
      }
    ]
  }
}
```

## The contract as built

Units A1 and A2 are built, and the built contract is the source of truth for them.

| Part | Where |
|---|---|
| Two services, `AddonService` and `HomeService` | [`addons.proto`](../../src/contracts/proto/lgtm/v1/addons.proto), generated into `src/contracts/gen/lgtm/v1/addons_pb.d.ts` and the Go package. |
| The JSON Schemas of `addon.json` and `addons.json` | `src/contracts/schemas/`, with tests over the worked cases and invalid documents. |
| The import for screens | [`src/frontend/src/server/addons.ts`](../../src/frontend/src/server/addons.ts), imported as `../server/addons`. |
| Sample data | [`addons.ts`](../../src/mock-server/src/addons.ts) and [`addon-sample.ts`](../../src/mock-server/src/addon-sample.ts) in the mock server, served in the page in sample mode. |

### What the screens import

- `watchAddons()` and `watchCommandCenters()`, called while rendering. Each returns the session's current snapshot, an `AddonCatalog` or `CommandCenters`, and `undefined` until the first frame.
- One function for each call: `addAddon`, `addAddonFromSource`, `createFromTemplate`, `setAddonOn`, `saveAddonKey`, `removeAddonKey`, `removeAddon`, `checkForAddonUpdates`, `updateAddon`, `refreshFolderAddon`, `listMcpCallers`, `createMcpCaller`, `revokeMcpCaller`, `createCommandCenter`, `saveCommandCenter` and `deleteCommandCenter`.
- `addonsOffered()` and `commandCentersOffered()`, which say whether the server offers each service, and `addonFailure(error)`, which turns an error into a sentence.
- The generated types `Addon`, `AddonCatalog`, `Installation`, `Manifest`, `Staged`, `View`, `CommandCenter`, `CommandCenters` and `WidgetEntry`.

### Rules of the wire

- Both watches use the repository's shared envelope: a `change` that is `all`, a full snapshot; `saved`, one record; or `removedId`; and a `position`. The first frame is `all`. A change to the index, the recommended set or the widget registry sends `all` again. Reconnecting follows the shared watch code.
- States, kinds, origins and levels are strings with the values listed in the proto's comments, such as `effective` of `off`, `on`, `needs_key`, `needs`, `errored` or `blocked`.
- Times are `google.protobuf.Timestamp`. An absent message is `undefined` in TypeScript, and an `optional` text may be `undefined`.
- A view's drawings are `small`, `medium` and `large` in TypeScript and `S`, `M` and `L` in JSON. A drawing is a one-of with the cases `figure`, `list`, `table` and `bars`. A condition is `{ field, operator, value }`, where `value` is any JSON value.
- `addAddon`, `setAddonOn` and `updateAddon` are the two-call actions of [Preparing and confirming](#preparing-and-confirming). Without `approve` they return a `staged` plan when one is needed; with the plan's `digest` they apply it.
- `addAddonFromSource` returns a new `id` and its plan; `addAddon` on that id confirms it.
- `saveAddonKey` keeps desired state. `removeAddonKey` deletes the key and keeps the installation.
- `Addon.sampleOnly` and `WidgetEntry.sampleOnly` mark records with no live data. `WidgetEntry.sample` holds their rows, requests and bars for sample mode.
- `WidgetEntry.available` is true for Studio's widgets and those of effectively-on add-ons. The registry holds every widget, the gallery offers only available ones, a grid hides placements of unavailable ones, and saving keeps those hidden placements.

In sample mode, a page opened for Setup or signed out starts with only the two shipped add-ons, both off.
A signed-in page starts with the mock's installations and the Release watch tab.
The sample keeps edits for the page's lifetime, never stores a key's value, downloads nothing and starts no process.

### Contract changes to make

| Change | Reason |
|---|---|
| Add `starting` to `Installation.effective`. | A process add-on is not on until it sends `ready`, and the screen must not say On before then. |
| Give `Staged` a list of grants, one for each member: its id, exact version, permissions, network lines, process and machine, and `key.inject` host. | The built plan merges permissions over the set, so it cannot show which add-on receives which permission, or bind each member's revision. |
| Add a log call for add-ons made by the person, for unit F3. | The panel's log has no call that reads it. |
| In the sample, remove shipped ids from `recommendedAddons`, and mark Local dictation `sampleOnly`. | Shipped add-ons are not cards, and no outside Voice add-on exists in the first release. |
| Drop `RefreshFolderAddonResponse.errors`. | It repeats `staged.errors`. |
| Make states and kinds generated enumerations, before the screens integrate. | The repository's other contracts use enumerations, such as `RunState`, and a mistyped string compiles. |

## Where each screen region gets its data

### The first-run step

| Region | Fields |
|---|---|
| "On this server" rows | Addons with `installed`: `manifest.name`, `manifest.kind`, `installed.effective`, `installed.desired`, `installed.missingNeeds`. The Studio MCP server is always installed; other shipped add-ons are installed when the person adds them. |
| Row action | Derived: Off gives "Turn on"; Needs a key gives the key field; Needs gives "Turn on" for the missing add-on. |
| Key field | `manifest.key.label`, `get` and `pattern`. "Save key" calls `saveAddonKey`, then `setAddonOn` with on. "Cancel" calls `setAddonOn` with off. |
| Card pool | Addons that are listed, not installed and not made by me. |
| Search | `manifest.name`, `line`, `by` and `kind` over the whole pool, whatever filter is set. |
| "Recommended" | `recommended`, in order, limited to the pool; empty gives the first six of "All". |
| "All" and kind counts | Counts over the pool after the search. |
| Paging | Six cards, then "Show more" adds six. |
| Empty search | The pool after search is empty: the line and "Clear". |
| Approval dialog | `staged` from `addAddon` or `setAddonOn` without `approve`; "Allow" repeats the call with its `digest`. A refused digest reopens the dialog with a new plan. |
| "Continue" | Depends on nothing. |

### The Add-ons page

| Region | Fields |
|---|---|
| Count line | Counts of `effective`: on, and needs a key; and the count of listed add-ons not installed. |
| Search | `manifest.name`, `line`, `by`, `kind`. |
| "All", "On", "Needs setup", "Made by me" | Counts after the search and the kind filter. "Needs setup" is effective needs a key or needs. "Made by me" is `madeByMe`. |
| "Clear" | Shown when any filter or search is set. |
| Groups "Added" and "Available" | `installed` present or absent. |
| Columns Add-on, Kind, By | `manifest.name` and `line`, `manifest.kind`, `manifest.by` or "You" when `madeByMe`. |
| Column Adds | The first generated "What it adds" line. |
| State or "Add" | `installed.effective`, or "Add". |
| Kind filter and counts | `manifest.kind`, counted after the search and the state filter. |
| Panel head | `manifest.name`, `manifest.kind`, `manifest.by`. |
| Switch | `installed.desired`. |
| Key field, "Replace" and "Remove key" | `manifest.key.label`; `installed.key.has` and `hint`, on or off. `saveAddonKey` and `removeAddonKey`. |
| "What it adds" | Generated from `manifest.provides`. |
| "Needs" | `manifest.needs`, with each needed add-on's name, kind and effective state, or its id when it is not listed. |
| "What it may do" | Generated from `manifest.may`, `network`, `key.inject.host` and `run`; while a plan is open, from `staged`. |
| "Details" | `installed.version` or `manifest.version`; `installed.sourceLabel`, or "Add-on list" when only listed; `installed.runsOn`; `problem`, `status`, `published`; check errors from `staged.errors`. |
| Primary action | "Add", "Add with {names}" from `staged.activations`, "Update to {version}" or "Update and allow" from `offer`, or "Refresh". Each is a two-call action. |
| Foot | "Remove" for every installed add-on except the Studio MCP server. A removed built-in add-on returns to the list people add from. |
| "Check for updates" | `checkForAddonUpdates`, then `index.readAt`. |
| "New from a template" and the machine choice | `createFromTemplate`; machines from the existing client watch ([`clients.proto`](../../src/contracts/proto/lgtm/v1/clients.proto), lines 16 to 28). Voice shows "Coming soon". |
| "Callers", in the Studio MCP server's panel | `listMcpCallers`, `createMcpCaller` and `revokeMcpCaller`; "Suspended" while the server is not effectively on. |

### Home

| Region | Fields |
|---|---|
| Tabs | Centers with `shown`, in order: Default, add-on centers, the person's own. Label `name`, with `by` for add-on centers. |
| "New" | `createCommandCenter`. |
| Scope chips and "Change scope" | `scope`; repositories from the website's existing repository data. |
| "Recent repositories" | Unchanged from today's Home. |
| Grid | `placements` whose `WidgetEntry` is `available`; in sample mode drawn from `sample`. |
| Widget title | `WidgetEntry.name`. |
| S, M, L and disabled sizes | `WidgetEntry.sizes`. |
| "Widgets" panel | Available registry entries, split into placed and not placed, with `from`. |
| Saving | `saveCommandCenter` after each move, resize or removal, keeping hidden placements. |

### Appearance

| Region | Fields |
|---|---|
| Interface | A device preference: Inter or the system font. |
| Terminal and code | A device preference: a font name. Suggestions are the bundled fonts and common names. |
| Terminal size, ligatures, preview | Device preferences. |
| "Add a font file" | Disabled. |

## Build order

Group A lets the three screen builds start; A1 and A2 are built.
Each later unit adds one thing that can be seen working.

| # | Unit | Needed by | Acceptance check |
|---|---|---|---|
| A1 | Built. The contract, generated code and schemas, as [The contract as built](#the-contract-as-built) says. | First-run, Add-ons, Home | Done, with the changes in [Contract changes to make](#contract-changes-to-make) still open. |
| A2 | Built. Sample data for both services. | First-run, Add-ons, Home | Done. Each screen build adds one scripted interaction in sample mode: prepare, confirm, a refused digest, and cancel. |
| A3 | The first-run step, built against A2. | First-run | The screen-build checks of the approved interface, in sample mode. |
| A4 | The Add-ons page, built against A2. | Add-ons | Same. |
| A5 | Home, built against A2, including view drawings over sample collections. | Home | Same. |
| A6 | Fonts by name in Appearance. | Appearance | A named font installed on the computer shows in an open terminal and the preview, and JetBrains Mono shows elsewhere. Size and ligatures change an open terminal. |
| B1 | The checker: schema plus context rules. | none | Every rule has a failing fixture and an error that names the file and field. The examples in [Errors](#errors) appear word for word. |
| B2 | Shipped records and the store of installations: desired and effective state, no activation. | none | A fresh server lists both shipped add-ons with desired off. |
| B3 | Activation: prepare, confirm, digest binding and the live switch, on an injected and verified Grok bot fixture. | none | Preparing the fixture plans it and the Studio MCP server, with each grant. A digest is refused after a revision, removal or machine change, and on second use. A turn-off during a switch cancels it. |
| B4 | Keys: versioned vault paths, the pointer transaction, the deletion queue, both vaults. | none | On each vault: a failed transaction on replace keeps the old key; a failed delete is retried; a reinstall never reads an old path; no response contains the key. |
| B5 | The index reader: link, redirects, limits, last good copy, `recommended`, `removed`. | none | With a local index fixture, the catalog has its recommended set. With the fixture gone, the copy is stale but present. A critical entry blocks the add-on. |
| B6 | The real website's catalog and state on B2 to B5. | First-run, Add-ons | The first-run step and the Add-ons page show the index fixture, and turn shipped add-ons on and off on a real server. Adding a listed package waits for D1. |
| C1 | Command centers on the server, seeds, scope. | Home | A layout arranged in one browser shows in another. Turning Release watch off hides its tab, and turning it on restores the arrangement. |
| C2 | Collections and the view renderer on real data. | Home | CI runs draws at each size from real runs. A widget with `runs` not granted never draws. |
| D1 | Packages: Git link and folder through one route, digest, safe reading. | Add-ons | A Git fixture with a symbolic link or 2,001 files is refused. A folder's "Refresh" with a new permission waits for approval. |
| D2 | Updates and "Update and allow". | Add-ons | An update that adds `agents.control` waits while the old revision runs. |
| D3 | Widget and Dashboard templates. | Add-ons | Each new template passes the checker, and after "Turn on" draws on Home with no edits. |
| E1 | `/mcp` with outside tokens and two tools: `list_requests`, and `answer_request` for the denial case. | Add-ons | A token with `requests.read` lists one tool and is refused `answer_request`. A call with only the website cookie is refused. A revoked token is refused. |
| E2 | The other eleven tools, with target checks and scope. | none | For each tool, a target in scope works and a target outside answers as missing. A project-limited token cannot read a repository-only run or usage grouped by account. |
| E3 | The "Callers" list in the panel. | Add-ons | A token is shown once. Turning the Studio MCP server off shows "Suspended" and refuses calls; turning it on resumes them; "Revoke" ends them for good. |
| F1 | The add-on sandbox profile and process start and stop on a client. | none | A fixture process starts on Linux and macOS, cannot open a network connection, and cannot read a repository folder. |
| F2 | The socket session, `mcp.call` and the broker. Needs E1. | none | `mcp.call` lists requests and is refused an ungranted tool. A request to the `inject` host arrives at a stub with the key, and its answer reaches the process without it. A private address, a redirect, an undeclared host and a request after stop are refused. |
| F3 | Restarts, status, the log call and redaction. | Add-ons | Three exits show "Errored". A status line containing the key shows without it. The log shows only for an add-on made by the person. |
| F4 | The Control template and the Grok bot fixture. | Add-ons | The template lists requests with no edits. The Grok bot answers a test request through a stub of xAI. |
| G1 | Voice capture and its WebSocket: the session check, the audio format, end on release, cancel on leaving the conversation. | none | Holding the button streams audio to a stub; releasing ends it; a person who may not send in that conversation is refused. |
| G2 | Talk with ChatGPT Live voice. | none | Talk sends a transcript as a message, an empty transcript sends nothing, and with no key the add-on stays "Needs a key". |
| G3 | Spoken answers. | none | A lead's answer plays, and pressing the button stops it. |

## Visible changes this design proposes

The approved mock is decided.
These go beyond it and wait for the owner.

1. The states "Errored", "Blocked" and "Starting".
2. The approval dialog in the first-run step, when adding turns on more than the card's own add-on or more than reading.
3. "Update and allow" and "Refresh".
4. The line "Run its own program on {machine}", and a machine choice when more than one machine can run it.
5. "Stop and resume agents" instead of "Start and stop agents".
6. A fourth line for ChatGPT Live voice, "Send messages to agents in your name", and its network line naming the lead's answers.
7. "13 tools" instead of the sample's 14, and a "Callers" list in the Studio MCP server's panel, with "All projects" and "Suspended".
8. "Coming soon" for Voice in "New from a template".
9. Merge requests in Release watch instead of pull requests, until pull request data exists.

## Later

| Item | Decision | Reason |
|---|---|---|
| Frame widgets and their template | Author code in a frame, served from a cookie-free origin with no Studio routes, a bridge bound to the frame and its grant, and an allowlist of routes it may open. | A frame on the website's address can still make requests to it. The boundary needs its own origin and browser tests. |
| Outside Voice add-ons and the Voice template | A Voice process with `voice.transcribe` and `voice.speak`, audio through the client. | The shipped voice proves the audio path first. |
| Font files and a Font kind | The server serves font files under the add-on's path, and the website adds a `@font-face` for each, so every device gets them. | The approved interface leaves "Add a font file" undesigned. |
| One file per add-on in the index repository | An action that runs the checker and regenerates `addons.json` at the same link. | The repository exists with one hand-kept file, and the link stays the same. |
| Team grants | Admins add, turn on, approve and save keys; members arrange their own Home and make their own add-ons. | Team is not built. |
| Private Git links | A connected GitHub account chosen for each source, with redirects held to that host. | Public links cover the first release. |
| Binary programs | One file for each operating system and processor. | Node.js covers the examples. |
| Automatic folder reload | Live reload limited to view changes that keep the grant. | "Refresh" goes through the same approval with less risk. |
| One-click rollback | Keep the previous revision and return to it with the current grant and removal policy. | Updates are rare before a public index exists. |
| Index signing | A signature over the index file. | Pinned commits and digests protect the content now. The owner placed hardening in the penetration-testing sprint. |
| A thread tool for outside callers | `read_thread` with an explicit conversation scope. | No caller has such a scope yet. |

## Open questions for the owner

| # | Question | Recommendation | Reason |
|---|---|---|---|
| 1 | Do the first-release cuts above hold, with frames, font files and outside Voice later? | Yes. | Every approved screen works without them, and each needs its own safety work. |
| 2 | Answered yes on 2026-12-14. Each kind has a template, by the owner's decision. May Voice show "Coming soon" until outside Voice add-ons exist? | Yes. | A Voice template needs the outside voice protocol, which is cut to Later. |
| 3 | Answered yes on 2026-12-14. Should a process run on a client machine rather than in the server? | Yes. | The server image has no runtime, and the client has a sandbox. The cost is that a bot stops while its machine sleeps. |
| 4 | Which add-ons form the recommended set at launch? | Only add-ons Studio makes: CI runs and Release watch. Shipped add-ons are not cards. | The authors in the mock are invented. |
| 5 | Answered on 2026-12-14: `addons.json` in the public repository `lgtm-studio-plugins`. Where does the default index link live? | A file on lgtmstudio.dev, later generated from a public repository. | The link then never changes. |
| 6 | Must the public index require an open-source licence? | Yes, as the HACS action requires ([source](https://hacs.xyz/docs/publish/action/)). | Anyone can then read what a process does. |
| 7 | Should index signing wait for the penetration-testing sprint? | Yes. | The index pins commits and digests now. |
