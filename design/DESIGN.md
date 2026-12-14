# LGTM Studio’s website design

The owner selected Field for light mode and Dusk for dark mode on 2026-11-05.
The owner decided on 2026-12-02 that the website in `src/frontend/` is the
reference for this document.

## What is approved

Field and Dusk are the two palettes in
[`src/frontend/src/css/tokens.css`](../src/frontend/src/css/tokens.css).
The website applies the same layout and state names in both modes.
The screens below describe the controls the frontend provides.
Some views appear only when the connected server offers the corresponding feature.
“Use sample data” opens the website with example records.

## The board and its lead conversation

A project in Define opens “End result”.
A project beyond Define opens “Command center”.
The Board is a separate tab when available.

On a wide project view, the lead conversation sits to the left of the
selected tab. The divider resizes the two panes. The conversation control
switches between the conversation and the selected view when space allows
only one pane. A menu beside the control selects a lead when several are
available.

## Operational controls

Sign-in, connection status, requests, agent controls, and delivery history
are available through their respective screens. A failed or stopped
agent’s conversation shows its state and the available recovery action.
A permission request shows its operation and any inputs the harness reports.
Connection-sensitive controls use the connection and the selected machine’s
availability to determine which actions are offered.

## Project branch placement

Files and Git share a worktree selection. Each shows its own picker.
The project’s assigned branch, worktree, machine, and merge target are
listed under “General” in Project settings. The selected worktree in
Files or Git changes the checkout being inspected. The top bar displays
the navigation hierarchy.

The owner starts a project with a goal. The server creates the project
and assigns its branch and worktree. The creation form shows the merge
target.

## How the modes behave

Field is the base token block. Dusk overrides the color tokens under
`:root[data-theme="dark"]`. The terminal uses dark surface tokens in both
modes.

“Appearance” offers “Field”, “Dusk”, and “Match system”. The first visit
uses “Match system”. A manual choice is stored in the browser. The
“Match system” option follows changes to the device’s setting.

## What the colors mean

| Role | Field | Dusk |
|---|---|---|
| Workspace and rail | Green-tinted white and soft green. | Muted plum and deeper plum. |
| Surface and elevation | White and pale green. | Progressively lighter plum. |
| Primary action | Deep green with white text. | Peach with dark plum text. |
| Text | Dark green and muted grey-green. | Pale text and muted pink-grey. |
| Running or successful | Green. | Soft green. |
| Waiting for attention | Amber. | Pale amber. |
| Failure | Dark red. | Soft red-pink. |
| Information | Blue. | Soft blue. |

Charts have a separate set of series colors. Added and removed lines have
their own backgrounds in a diff.

## Type and reading

The website serves Inter and JetBrains Mono with the frontend assets.
Inter is used for interface text. JetBrains Mono is used for code and
other monospaced values.

The general reading measure is 68 characters at a line height of 1.6.
Conversation and end result text use the reading tokens of 14 pixels,
a line height of 1.62, and a measure of 66 characters. The conversation
pane has a shared frame for its header, messages, and composer.
The board and sprint layouts use the available width for lanes, facts,
and task lists.

## Interaction rules

A tree row has a link and a separate disclosure button. The link selects
the repository, project, or team. The disclosure button opens or closes
its children. A double-click on an expandable row also toggles its children.

Selected tabs and sidebar entries expose their current state. Status colors
appear with words, icons, or accessible names. Dialogs contain keyboard
focus while open. Reduced-motion preferences remove interface transitions
and animations.

Direct request links can open the relevant conversation or detail. A
thread that opens at a specific message scrolls to that message. A thread
that opens without a message link starts at the latest turn.

## Visual constraints

Dusk uses several levels of plum for the workspace, navigation, and raised
surfaces. The interface uses shared color roles for text, fills, borders,
actions, and status. Its working screens use labels for navigation and
controls. Tooltips and confirmation text provide details for individual
actions.

## Scope and workspace controls

The sidebar tree moves between the repository, project, team, and agent.
The top bar shows the current place. Each scope supplies the tabs and
controls available there. Files and Git use their shared worktree picker.
A terminal uses the project worktree or the repository’s main checkout
when opened from one of those scopes.

## Home gathers work across projects

Home opens to “Needs attention”. It lists open requests across
repositories and projects. The sidebar’s “All projects” control opens a
separate inventory with search and filters for all, open requests, and
archived projects. The inventory has a “New project” action.

## Sidebar groups controls by purpose

Home and “Find project or agent” are at the top. “Terminal” follows when
sessions are offered. The “Repositories” heading has controls for “All
projects”, the tree filter, and “Add a repository”. Repositories contain
projects. Project rows can disclose the lead and the teams. Team rows can
disclose agents.

The footer shows Machines, the online count where available, and Usage
when offered. It also holds the connection’s service name, Settings, and
log out. Settings can carry a dot for failed deliveries.

## Density and machine-aware creation

Compact is the initial density. “Appearance” can switch it to Regular.
Machine choices in “New project” govern which repositories and harness
sign-ins are available. An offline machine remains visible and disabled.
A missing checkout can open “Add a repository” on the chosen machine.
The project form keeps its draft when that dialog returns.

## The first run

The guided first run was set on 2026-12-07. The design is
`docs/specs/2026-12-07-guided-onboarding-design.md`, and the mock is the
“Guided” variant of `design/builds/onboarding-variants.src.html`.

### Welcome, server connection and login

While no server is chosen, the welcome asks “How do you want to use
Studio?” with three cards. “Personal” is free and starts at once: the
website connects to the server that served it, asks the owner secret
when the server needs it, and opens the agent step. “Pro, Team or
Enterprise” shows a disabled “Coming soon”. “Studio server” opens the
connection screen. “Use sample data” stays at the foot of the welcome.
The tab remembers the choice, and “Change server” opens the connection
screen without the welcome.

The connection screen accepts a server address. Its actions are “Connect”
and “Use sample data”. The login screen has an owner secret field and a
visibility toggle. It exposes connection, rejection, and loading states.

### Agents, Models, repositories and done

First run opens after sign-in on a newly synchronized server with no
repository when setup has not been marked complete. A wide screen shows a
step rail with “Agents”, “Models”, “Repositories” and “Done” beside one content
column of 540 pixels, with Back and the step’s actions in a foot bar. The
rail opens any step already reached and ends with “Skip setup”. A phone
hides the rail and shows “Step N of 4” with “Skip setup” above the step,
and the primary action spans the foot. The welcome opens as the step
before Agents when the tab has not passed it.

The agent step, “Choose your agents”, is drawn the same way on the sample
and on a server. A desk shows the path and the step above the title, as
“Personal · step 1 of 4”. It lists every agent of the Agent Client
Protocol (ACP) registry, as the owner decided on 2026-12-07. The agents
found on the machine come first, under a line such as “On this computer ·
2 ready · 1 needs a sign-in”. Each row has the agent's mark, its name, a
line such as “Through the claude-agent-acp adapter 0.113.0” or “Version
0.172.0”, and either “Ready” or “Needs sign-in” with “Sign in”. On a
server, a harness is ready when a sign-in of the server works on a machine
or when a machine described it as signed in. “Add more agents” follows as
a grid of cards with how each one installs and “Add”, then “Custom ACP
agent”. A custom agent takes a name, a command and arguments, and it is
ready without a sign-in. A server runs only Claude Code, Codex,
Antigravity CLI and Cursor today, so its other registry agents and the
custom agent show “Coming soon” with a disabled “Add”, as the hosted plans
do on the welcome. On the Personal path, the step approves the computer
that hosts the server, which the server marks from the token of its own
command, under the name that the approval card offers; any other machine
that waits shows its approval card above the agents. “Skip for now”
advances without a ready sign-in.

The owner decided on 2026-12-08 that Models follows Agents on every guided
path. Models uses a wider content column for its matrix. “Back” returns
to Agents with the draft intact. The repository step's “Back” returns to
Models. Skipping sign-in still opens Models with an empty state.

The repository step, “Add repositories”, has the tabs Folders, GitHub and
Git link, which add to one selection; the primary action counts it, as
“Add 3 repositories”. The step can choose a machine when several are
online. Folders scans the Studio folder at once. A scanned folder selects
nothing, as the owner decided on 2026-12-07, so the person chooses each
repository. Each row shows the name, the path, the branch and whether
it is clean, and a repository that Studio has is disabled. Each folder
counts its picks, as “2 of 12 selected”, and “Select all” and “Select
none” act on one folder. A folder of more than 8 repositories shows a
filter by name or path above a list that scrolls, and “Select all” then
takes only the repositories that the filter shows. “Add folder” opens the shared client folder picker and scans its chosen folder,
and a folder without repositories gets “No .git folder in it or the 3
levels below”. GitHub signs in with GitHub’s device flow: the one-time
code with “Copy code and open GitHub”, then “Signed in as” the login,
“Install on GitHub”, the accounts, a search, and the repositories, where
one that is on the machine is disabled with its folder. An expired,
declined or failed sign-in offers “Try again”. Git link takes a
repository link and shows the chosen clone destination with an editable folder name. A new row for the clone follows the link’s name until the
name is edited. The path line shows the folder and the name. “Choose…”
picks another folder, which is hinted as outside the Studio folder. An
empty name, a path or a name that the folder has already turns the line
red and disables the add.

Done lists each repository with its folder and its state: adding,
cloning, added, cloned or failed, with the reason of a failed clone. A
clone goes ahead without a signed-in agent, and its row says that the
agent starts when the person chooses one on the repository page.
“Start your first project” opens the first project, which takes a goal
and shows the repository, machine, and lead in its summary. It includes
the supported run-mode choices. The Git-message writer belongs to the
Small jobs ladder in Models. Repository file approval
can appear when the server offers it. “Open Home” and “Skip setup”
record completion and open Home. Creating the first project opens its
“End result”, with an “Open project” action when the setup flow first
presents repository file approvals.

## Models, set on 2026-12-08

### The shared page and its reading order

“Models” appears in the guided first run and in service, project and
repository Settings. The owner replaced the page's layout on 2026-12-13.
The build contract is `design/builds/models-page-handoff.md`. A scoped
page names its project or repository in its heading line. The page uses
the normal type, spacing, border and focus tokens.

The page has two views behind one switch. “What runs” opens first.
“Studio’s guide” is the read-only evaluation. Both views use one matrix.
Its rows are kinds of work in five groups: Leads, Builders, Test writers,
Reviewers and Small jobs. Its columns are Low, Medium and High
complexity. Builders has nine area rows of three cells. Test writers and
Reviewers each have one row of three cells. A lead role and Small jobs
each have one cell across the three columns. The lead roles can expose
their work-area rows.

A cell in “What runs” names the first choice, its effort and the next
choice. A cell carries a mark only when it differs from Studio’s pick,
is set at this scope, has an unsaved edit, or is falling back. Filters
show all work, changed work, or work that is falling back today.

A Guide cell shows the evaluated model and effort for one signed-in
harness. A switch picks the harness. “Provisional” and “Not evaluated”
are text labels. Evidence details explain the limits of the evaluation.
Current unavailability is separate from the evaluated winner. Changing
availability never replaces that winner with the launch fallback. A
Guide cell is never a setting and takes no selection.

On the screen, a ladder is an “order”, a rung is a “choice”, and a later
rung is a “fallback”. A cell shows a short model name. The launch
identifier appears in the model menu.

### Ladders, scope inheritance and launch previews

A ladder is an ordered list of concrete harness, model and effort choices.
Each rung shows its origin and any provisional mark. A work override
starts with the inherited ladder. “Use group default” removes that exact
override. A group edit preserves explicit work overrides, including one
whose choices happen to equal the group.

The server resolves project, repository, service and shipped choices in
that order. An exact work override takes precedence over its group only
within the same scope. An empty or exhausted override remains visible
as “Overridden”. The preview names the skipped scope and its reason.
It then names the replacement scope. The selected preview says “Studio
would use” and gives the model, effort, rung, machine and account.
A preview is not launch confirmation. An actual fallback creates a
durable attention item and launch history on the server.

“Inherit” at project or repository scope previews the configured
replacement before removing the local choice. “Inherit all” affects only
that editing scope. A repository's “Preview in project” names the selected
project. The project preview can mask the repository's saved ladder
without changing it. Settings remains available before a repository has
its first checkout.

The test-writer explanation requires a different model from the builder.
The reviewer explanation requires another vendor unless the owner grants
an exception for the recorded scope. Small jobs chooses one writer for
commit and pull request messages. Model capability tags determine which
choices are allowed. A disabled choice explains the missing permission
or current availability reason.

### Editors, saves and list comparisons

A person selects one cell, a row, a group, or several cells. A side
panel edits the order for the whole selection. The panel shows the
choices as a numbered chain. Each choice has a model menu, an effort
control, Move up, Move down and Remove. Every ordering control names
its choice in its accessible label. The choice that would launch says
“Runs now” with its machine and account. A skipped choice gives the
server's reason. The panel lists Studio’s pick for each harness beside
the order.

Every edit changes the local draft at once. The step named “Apply to
draft” was removed on 2026-12-13. The page's Save action writes the
complete edit atomically. An edit to several cells lists the explicit
work overrides in the selection. It keeps them unless the person
chooses to replace them.

At widths of at least 1,024 pixels, the panel sits beside the matrix.
Below 1,024 pixels, it fills the viewport as a sheet with a scrolling
body and reachable footer. The heading can wrap. Controls have visible
keyboard focus. Phone targets are at least 44 pixels. The page and
sheet keep long labels within the viewport at 390 pixels.

An unsaved-change count remains visible when filtering. Back to Agents
retains the draft. Leaving an editing scope asks before discarding a
draft. Failed saves retain the draft.
Concurrent changes offer a comparison with the latest choices. An
unknown save outcome retains its original request until a retry recovers
that outcome. A new user session does not inherit the previous session's draft.

Guide reflects the current evaluated list. Saved Defaults remain concrete
choices until the person accepts a suggestion and saves. The comparison
places each saved ladder beside Studio's suggestion. Checkboxes select
the classification slots to accept. Explicit work overrides remain
listed as preserved. Acknowledging a list version changes no ladder.

The guided primary action saves the initial fill or the edited draft
before continuing to Repositories. Models does not complete setup.
Done still owns completion. No onboarding, list or settings action
sends telemetry.

### Machine scope in each deployment mode

In single node local mode (SNLM), availability comes from the one local
client and its eligible Studio sign-ins. In single node remote mode
(SNRM), it comes from the person's one client rather than the hosted
server's installed programs. Neither case needs a machine selector.

In multi node local mode (MNLM), the preview identifies an eligible
client on the local network and its account. In multi node remote mode
(MNRM), it identifies an eligible client connected to the hosted server
and its account. “On machine” constrains the preview when there is more
than one client. An explicit machine constraint cannot silently move
the launch to another client. The browser supplies no model inventory.
Scope precedence and capability rules are the same in all four modes.

### Website controls that remain unfinished

The server records structured owner grants and coalesced fallback history.
The website does not yet expose grant issuance or a Models attention
history page. Issue 2141 records those gaps. The Models browser walks
therefore check those server boundaries through the real contract and
disposable database. They do not establish that those missing controls
are available to a person using only the website.

## Visual foundations, set on 2026-11-08

### One type scale

The interface text tokens are 11, 12, 13, 15, and 20 pixels. The body,
medium, and strong weights are 400, 500, and 600. The phone layout uses
the 16-pixel input token for the text fields covered by its responsive
rules. Tables can align numbers with tabular figures.

The two bundled Latin variable fonts total 79,688 bytes before transfer
encoding. The conversation content and composer use a frame up to 700
pixels in the project shell.

### Spacing and shape

Spacing tokens run from 4 to 48 pixels in 4-pixel steps. The small,
medium, and large radii are 5, 8, and 12 pixels. A pill token rounds
badges and other pill-shaped controls.

### Controls

The density tokens provide the shared row height, control height, inset,
and group gap. Larger controls use a separate density token. Components
such as the sidebar targets, Git rows, and conversation tools have their
own measurements.

### Color and icons

Field and Dusk share the same color roles. The default text color carries
the main content. Muted and faint roles are used for supporting values.
Lucide icons appear in the navigation and controls. Icon-only buttons
use accessible labels, with tooltips where supplied.

### Motion, focus, tabs, and dialogs

The short motion token is 120 milliseconds. The long motion token is
240 milliseconds. Reduced motion sets the interface animation and
transition durations to zero. The tab row scrolls horizontally when
the available width is smaller than the labels. Dialogs use a scrim and
keep focus inside while open.

## The application shell, set on 2026-11-08

### The sidebar folds into a rail

The expanded sidebar starts at 264 pixels. The handle resizes it from
220 to 420 pixels. The Home key on the focused handle resets the width
to 264 pixels. Clicking the handle folds the sidebar. The folded rail
is 48 pixels wide. It retains Home, “All projects”, Find, and “New
project”. It can also show the pinned and current project tiles, Terminal,
and the footer controls. A pointer that rests on the left edge of the
window for 1,500 milliseconds slides the whole sidebar over the page.
The sidebar slides away after the pointer leaves it. A click on the
edge of the rail unfolds the sidebar. A drag of that edge to the right
past 24 pixels also unfolds it.

### Sidebar rows

A row uses the density’s minimum row height and can grow for wrapped
names. Expandable rows have a 20-pixel disclosure target. Leads have
their own row. An open request count or stage can appear on a project
row. Archived projects are hidden from the repository tree.

A tree of more than nine repositories lists the open repository and at
most eight others with open requests, projects, or a working repository
agent, those with requests first and then the most recent. They keep
the tree's order. "All repositories (N)" follows them and shows every
repository, and "Show fewer repositories" folds the list again. Eight
rows fit with an open project on a laptop screen and in the phone's
drawer. The rule dates from 2026-12-07, when 149 added repositories
filled the sidebar.

### The top bar and the titles

The top bar is 44 pixels high. Breadcrumbs name the repository and project
when present. They add the team, agent, sprint, or task when that scope
applies. The earlier crumbs are links. The final crumb names the current
place. The bell and connection indicator sit on the right.

### The tab row

The tab row has a minimum height of 38 pixels. It carries the project,
repository, or agent views. The conversation control and its lead picker
can share this row. On narrow project layouts the conversation control
uses a short label, such as “Lead”. The label on an agent view names
the agent. “Status” can carry the current phase in muted text. At
1,100 pixels or less, that extra text is hidden.

### The two switchers

“Find project or agent” opens the search dialog and returns results by
scope. “All projects” opens the inventory. When available, the tree
filter keeps projects with open requests in view.

## Connection, the bell, and empty states, set on 2026-11-08

### The connection indicator

The connection indicator uses a word and a colored dot. Its menu shows
connection details and offers “Reconnect now” where applicable. On the
phone, the dot remains visible and the word is hidden.
The connection can say “Live”, “Reconnecting”, or “Offline”. During
startup it can show the count of recovered agents.

### The bell

The bell includes special entries for lost agents, failed machine
actions, and supported usage, review, test, or file approval notices.
It then lists up to six ordinary open requests in oldest-first order.
A request row gives its kind, title, and relative age. The footer
opens Home through “Open Home” or “View all” with the request count.

### Empty states

A board keeps its lanes while empty. A table can keep its columns and
show a row such as “No tasks”. Other views use a short noun label such
as “No commits” or “No file selected”. A view may keep an action or
link with its empty state.

## Home and its requests, set on 2026-11-08

### Order and age

The open list starts with the longest-waiting requests. Its table can
sort by other columns. The age turns amber at one hour.

### Filters

The toolbar has Search, the request type segments and counts, Repository,
Project, and “Show answered”. “Clear” appears when the relevant filters
or search are active. The phone can scroll the type segments sideways.
A phone notification invitation appears when its conditions are met.

### Rows

The table shows Title, Type, Repository, Project, Stage, Agent, and
Waiting. On the phone the title and wait share the first line. The type
and agent share the second. The project takes the third. Repository,
stage, and column headings are hidden in that layout.

### Answered requests

“Show answered” adds the closed list below the open list. It includes the
answer or outcome and when it happened. Its latest entries are first.

### Expanded rows and request blocks

An open server request can expand underneath its row. Repository file
approval also has an inline detail. Several rows can be expanded at once.
Sample questions and approvals open the matching entry in Questions.
The server bell can open a request in a conversation or a dedicated view.

## The composer and agent threads, set on 2026-11-08

### One input over one tool row

The textarea grows with the draft. The tool row contains the controls
available for that agent. They can include attachments, task context,
model, effort, subscription, and send or cancel. Model and effort
changes can take effect from the next turn. The context meter uses a
percentage when usage is known. The conversation and the composer stay
under the same recipient header.

### A stopped or failed agent

A stopped or failed lead on the server keeps its message box and draft.
The state line gives the reason when one is available. “Resume” can send
the draft or start with an empty input. A thread running interactively
offers “Open terminal” for input.

### What a thread shows besides messages

Adjacent tool activity groups into a collapsible block. The owner’s
messages sit on the right in a tinted bubble. Agent messages sit on
the left. The thread preserves its position when it loads older
messages above the visible turn. It follows new turns while at the end.
“Latest” returns to the end of the thread.

An agent thread shows the agent, state, and activity or run information.
Agent controls can include stop, configuration, and compaction. Request
entries appear in the conversation at their message. On a project lead
thread the waiting dock starts folded. Direct conversation views can
show the pending cards. A command offered for pasting opens the
terminal and puts the command at the prompt.

### Add context

The composer shows selected context items as removable chips. Attachment
controls can accept files or images. A task context picker appears when
the current conversation supports task references.

## The board, sprints, tasks, and wide screens, set on 2026-11-08

### Board cards

The Board offers Board, Table, and Roadmap with Search and an Epic
filter. The mode and filters are in the address. Focus hides the
application shell. Escape leaves Focus.

The server board has Planned, In progress, Review, and Done lanes.
The sample board also has Backlog. A card shows its identifier, priority,
title, and progress. It can also show an epic, an open request, a phase,
or a team. The board can show the goal on hover. Dragging can reorder
cards and request a move between lanes. A gate can refuse the move and
leave the sprint in place. The lane dims and can show what the move
requires. Board lanes are 200–320 pixels wide on desktop. A 36-pixel
fade marks an edge that has more lanes out of view.

On the phone, the toolbar wraps. The lanes scroll sideways and the lane
links jump to their columns. A lane is up to 300 pixels wide and leaves
48 pixels of the viewport for surrounding space when the phone is
narrower.

### Sprint and task pages

A sprint shows its identifier and title. “Requests” appears when the
sprint has open requests. It opens first in that case. “Tasks” normally
opens first in other cases. A sprint with a plan and no tasks opens
“Plan” first. The sprint navigation can move to adjacent
sprints. “Add task” is available when supported.

The sprint rail takes 224 pixels on wide layouts. It gives the phase,
movement controls and checks, goal, and facts. It can include linked
end result statements, outputs, and evidence. A gated move can ask
for confirmation in the sprint view. The plan shows its content and
can link to its headings.

A task opens inside the sprint’s “Tasks” view. The rail then lists the
sibling tasks. The task detail identifies the owner and shows status,
kind, and points as available. It can also show the brief, prerequisites,
completion conditions, plan, files, outcome, links, handoff, and
history.

### Tables

At a sprint pane width of 600 pixels or less, the header carries the
facts, goal, and move controls. The desktop rail is hidden. The narrowest
table uses a stacked row below 480 pixels of table width. It puts the
identifier and title on the first line. It puts the owner and status
on the second. At
900 pixels of sprint pane width, the table shows owner names and points.

### The thread panel and wide screens

In the server project shell the conversation starts at 42 percent of
the workspace, bounded to 440–560 pixels. The divider can reduce the
conversation to 320 pixels and reserves 360 pixels for the selected
view. The shell uses one pane at a viewport width of 1,100 pixels or
less. Git, Files, and Messages have their own list widths within the
selected view.

## Git and the terminal, set on 2026-11-08

### Git’s checkout and lists

The worktree picker sits above “Changes” and “History”. “Conflicts”
appears for a merge with conflicts. The picker identifies the checkout
and can show its machine and changed-file count. The synchronization
controls offer refresh, fetch, pull, or push according to the checkout.
History lists commits and opens their affected files in the diff pane.
Changed-file rows are 26 pixels high on desktop and 36 pixels high on
the phone.

### The commit pane

“Changes” puts the commit form above the staged and unstaged lists.
The lists provide staging, unstaging, and discard actions where
available. Selecting a file opens its diff. A wide layout has a list
and a detail together. On the phone the selected diff replaces the
list, with a back control to return to the files. The phone uses a
unified diff. Desktop offers Unified and Split where applicable.

### Conflicts and integration

The conflict view can compare Ours, Theirs, and Base. It shows the
result and provides controls to mark a file resolved, continue the
merge, or abort. The comparison panes stack when the conflict pane is
narrow. Git also shows the actions the selected checkout supports, such
as updating from base, integrating a team checkout, or opening a
project’s merge review.
The merge review can show checks, commits, and changed files. It
offers “Approve without evidence” when the required evidence is missing.

### Terminal sessions

The terminal opens below the current view. It takes 45 percent of the
workspace height with a minimum height of 200 pixels. The shortcut
is Control and backtick. Opening it from a project uses that project’s
checkout. Opening it from a repository uses the main checkout. Global
views can open a chooser for a repository or machine.

A server terminal uses the xterm display. Its session row has a plus
for “New session”. The empty view has a labelled “New session” button.
An owner shell can be renamed from its menu or by double-clicking the
tab. That shell can also be closed. An interactive agent terminal has
its own session controls. The menu can copy the buffer, clear
scrollback, or select a font size from 11 to 18 pixels. The phone
layout wraps its terminal toolbar and exposes extra keys beneath the
session row. These include Escape, Tab, Control, the arrow keys, and
shell punctuation.

## The service pages and Project settings, set on 2026-11-08

### Shared controls on these pages

Settings opens from the sidebar footer. The desktop Settings navigation
is a sticky 208-pixel column beside a content pane up to 900 pixels
wide. The phone uses a horizontal navigation row. Setting rows can
stack on the phone. Switch rows retain their compact layout.

### Notifications

The Notifications page has phone and email setup, event switches, and
quiet hours. “Recent notifications” is beside the settings at wide
widths and stacks below them at narrower widths. The list starts with
up to 12 items. Rows are grouped by date. Each row can show an unread
dot, event type, linked title, source, delivery state, and time.
“Mark all read” updates the unread state. A failed delivery can offer
“Retry” when its carrier is available.

On the phone, the kind and time share the first line. The title uses
the second line. The source and delivery controls use the third.

### Machines and subscriptions

“Machines” shows the online count, pending pairings, and “Add machine”.
Its table has Machine, Role, Status, Address, Harnesses, Agents,
central processing unit (CPU), Memory, and Last seen.
The row menu holds the actions for that machine, such as rename, scan,
add a repository, or remove. Removing a machine asks for confirmation.
The master cannot be removed from the table.

An expanded machine shows “This machine”, its harnesses, repositories,
and “Worktrees and agents”. Agents and Tests can be machine roles.
On a phone the table keeps the machine, status, agent count, and
actions visible. The expanded layout stacks its details. Harness
sign-ins and their configuration have their own “Harnesses” page.

### Service settings

The first group in Settings contains “Machines”, “Harnesses”,
“Notifications”, and “Workflows”, followed by “Agent files” when
offered. The settings sections under that group are “Appearance”,
“Defaults”, “Models”, “Remote access”, “Stall watch”, “Workflow”,
“Connections”, and “About”.

Appearance has the theme, density, sidebar fold setting, and a preview.
Theme and density are stored in the browser. The server settings use
their own available controls and save states.

Defaults covers starting choices for new agents. Remote access can show
requested and effective website settings as well as a check-in interval.
Stall watch covers stall detection and failure handling. Workflow exposes
the build loop’s defaults and overrides. Models holds the ranked
choices for agents and Git messages. Connections manages the
supported accounts. About shows service information.

### Project settings

Project settings can show “General”, “Agents”, “Models”, “Workflow”, “Previews”,
and “Agent files”. General holds the project’s name and goal. It shows
its code placement and identifiers. Project actions include archive,
restore, and delete when available.
Workflow covers project rules and overrides. Previews lists the
project’s entries with controls for their name, command, port, and
machine.

### New project

The form opens with “Goal”. “Run on” comes before “Repository”.
“Merge into” chooses the base, and a new repository choice can ask for
its name. “Project lead” groups Harness, Model, Effort, and Subscription
as applicable. Run mode and Permission are offered where supported.
The selected machine determines which sign-ins can be used. The server
can require an eligible sign-in before creating the project. Creation
opens the project’s “End result”.

The form is up to 520 pixels wide. The compact label column is 100
pixels. At 440 pixels or less the label column is 84 pixels. The
footer wraps when its controls do not fit.

## The phone, set on 2026-11-08

### The top bar

At a viewport width of 860 pixels or less, the top bar keeps the menu,
breadcrumbs, bell, and connection dot. Breadcrumbs can truncate in
the available space.

### The drawer

The menu opens the navigation drawer over the current view. It is up to
320 pixels wide and takes at most 88 percent of the viewport. The
repositories scroll between the header and footer. A scrim or a
navigation selection closes the drawer.

### Lists and tables

Home uses stacked request rows. Machines hides secondary columns and
retains its table. The board retains its horizontal lanes. Git and
Questions switch from list and detail to one of those views at a time.
Several other layouts use the width of their own pane to adapt.
The shared phone styles set a 36-pixel minimum for buttons, inputs,
and selects. Icon buttons have a 40-pixel target under the shared rule.

### Tabs

Tabs can scroll horizontally. The active tab remains the current
navigation target. The lead control can switch between the conversation
and the selected project view.

## Layout and density, set on 2026-11-10

Platforms: desktop website at a desk; Electron desktop app later; phone
website for review.

The website starts in Compact. A row is 30 pixels high. A control is
28 pixels high. A region inset is 10 pixels. A group gap is 20 pixels.
A large control is 34 pixels high. Regular changes those values to 36,
32, 12, 24, and 38 pixels respectively. The values live in
`src/frontend/src/css/tokens.css` under `--row`, `--control`,
`--inset`, `--gap-group`, and `--control-lg`. The top bar and tab
row have separate tokens. Individual components can specify their own
row or control size.

The sidebar is on the left. A wide project view places its lead
conversation next to the sidebar and the selected tab to its right.
The view uses one pane when the viewport is 1,100 pixels wide or less.
A direct entry to a project’s “End result” during Define can start
with the conversation visible. Selecting a tab brings its content
into view.

Home, All projects, and project test results use tables. The board uses
sprint cards. An empty table can keep its headers and show a single
empty row. A design view can use a secondary tab row above a list or a
canvas. The Design file’s own bar contains its navigation and canvas
controls.

A question or approval in a thread starts with a brief. The available
buttons depend on the request kind and its state. An approval shows the
command or operation and folder when supplied. The question details can
show the question, background, impact, rationale, choices, and
references. Question and approval details in sample data use “Questions”.
Server requests can show details and answer controls inline. The
connection and request state govern the available actions.

## Agent names, set on 2026-11-10

The naming decision on 2026-11-10 was to use role names for agents.
The website displays the agent name supplied with its record. It can
include the team when the location needs that context. Role glyphs
identify agents in the navigation and conversation. Project titles can
show a pending name until the server supplies it.

## Libraries, set on 2026-11-10

The website is a Preact and TypeScript application built with Vite.
It uses the Protocol Buffers contract for server data. Icons come from
the frontend’s Lucide collection. Fonts are bundled with the static
site. Common menus, dialogs, tabs, and toasts live in the frontend.
The terminal uses xterm.

Dragging uses dnd kit, approved on 2026-12-14. The website has no React
compatibility layer, so it takes the framework-free `@dnd-kit/dom`
package at an exact version.

## The Project view, decided on 2026-11-20

### Command center and project navigation

“Command center” is the project’s landing view after Define.
Its widgets can show open requests, active agents and sprints, completed
tasks, and other project measures. The arrangement control can change
the displayed widgets and reset their layout. The lead conversation
can be opened alongside the center.

The project row of views includes Command center, Board, End result
during Define, Questions, Status, Messages, Actions, and Design, as
available. Agents is conditional. Files, Git, and Settings are the code
and configuration views. Actions and tests use their available server
data.

### End result and Status

“End result” houses the project’s statements and scope. During Define
the lead conversation can refine the statements. “Status” groups work
under Overview and Reviews, with an End result or Finished view when
applicable. It presents phase, owner input, outputs, and review material
where available. The Finished view shows completed project information
after review.

### Messages and agents

“Messages” is the project’s board of channels and posts. It can show a
waiting view, counts, search, and filters for type, author, and open
items. A post can open a reply thread. The address retains the
channel, thread, and filters.

“Agents” shows the project’s agents and their current states. A team
or agent can be opened from the tree. An agent route can show its
task, runs, and conversation. An interactive agent session can open
its terminal.

### Actions and tests

“Actions” lists recorded action files and runs. A run can show its
state, timing, and detail. Where project tests have their own view it
shows test runs and results. The repository’s Tests view can provide
test settings, runners, and history.

## The Questions view, approved on 2026-11-22

“Questions” groups waiting and answered entries. The desktop can
select the oldest waiting entry at first. On the phone, choosing a
row opens the detail with a way back to the list.

The detail gives the question or approval, its author, and any related
statement or context. Question choices and a written answer appear
when offered. Permission details can show the action, folder, inputs,
and available decisions. A detail can link back to its conversation
or show references with the answer. An answered item shows its outcome.

## The command center and a repository’s view, decided on 2026-11-24

The repository has its own “Command center”, “Board”, “Design”,
“Files”, and “Git”. Actions, Tests, and Settings appear when available.
A tracked repository that needs setup shows its clone or attach
controls. The repository command center can show a main branch control.

The repository board collects sprints from its active projects. The
project filter replaces Epic. Cards and table rows identify their
project. The Roadmap groups its sprints by project. Choosing a sprint
opens it in its own project.

## Arranging widgets and choosing a lead, decided on 2026-11-24

The “Widgets” menu can show or hide widgets and reset their layout.
“Arrange widgets” exposes ordering and sizing controls. The grid
adapts to the width of the view. Repository and project layouts have
their own settings.

The conversation’s lead menu selects which lead appears in the left
pane. A direct link to a message can open its thread at that message.

## Adding a repository, decided on 2026-11-24

“Add a repository” accepts a remote and can list repositories from a
connected account. “Use a folder on a machine” opens the folder flow.
A known remote can be tracked before it has a checkout. The repository
setup page can clone it on a selected machine. The folder flow can
inspect an existing checkout and add it.

“Connections” shows the service’s supported account connections and
connection actions. A repository already tracked in the account list
has an “Open” action. A private repository can carry a lock icon.

## GitHub connections

Connections can list accounts connected with a GitHub App or with a
token. The GitHub App flow offers a personal or organization account.
When both connection methods are available, the screen can show which
one the service uses.

## A repository’s Design view, drafted on 2026-11-24

A repository’s Design can show Screens, Design file, Browser, and
Architecture. A project can also show Changes, Components, and Data.
The visible pages depend on the server’s features.

### Screens and Design file

The repository’s Screens table lists its recorded screens. “Changing
in” can link to projects with a corresponding change. The project view
shows its own recorded work and can offer review actions for a change.
“Design file” has a separate canvas view with categories, items, and
frame controls. Recorded flows can appear in that view.

### Browser and Architecture

The Browser page opens available project previews. It has an address
and viewport controls. Project “Previews” settings configure the
available preview entries. “Architecture” shows the map for the
selected scope where the server provides that data.

## Identifiers for sprints and tasks, decided on 2026-11-24

The sprint and task views display the identifiers carried by their
records. Project settings can show the project’s identifier prefix.
One identifier appears where the board or task list needs to refer to
the corresponding record.

## Labels and procedural text, decided on 2026-11-24

Labels such as “Open requests”, “Active agents”, and “Breakdown” name
the contents of their views. Empty views can use labels such as “No
posts”. Confirmation dialogs explain the consequence of their action.
Pairing and harness sign-in can still show the steps of their procedure.

## Harnesses, sign-ins, and usage

“Harnesses” shows the available harness installations and sign-ins
on machines. “Add harness” chooses from the offered catalog and can
show a confirmation with its install command. The sign-in flow can
offer account or credential choices supported by the harness.

“Usage” shows account limits and warnings when offered. Its detail
can show a usage breakdown and the available model and cost figures.

## Workflows and agent files

The owner approved the diagram editor on 2026-12-12.
“Workflows” opens a table inside Settings.
The table lists repository overrides, the server override, and the shipped workflow in precedence order.
Opening a row uses the full content width beside the application sidebar.
The top bar retains Settings and Workflows as breadcrumb links.

The editor header shows the workflow name and version.
A changed draft offers Discard changes and Save as version N.
The toolbar offers Diagram, Text, Add phase, Add transition, and Add rule.
Transition labels are visible initially.
Fit and zoom controls change the diagram's viewing scale.
A single draft holds every change across both views and the selection panel.
One save creates the next version.
An older version opens as a draft against the latest version.
A concurrent save preserves the draft and offers the competing version.
Leaving an unsaved draft requires a discard decision.

The owner approved the top-to-bottom diagram on 2026-12-12.
The diagram has two columns, Once per project and Every sprint.
The project column appears on the left.
The sprint column appears on the right.
Each column begins with a heading and Start marker.
Phases follow their file order from top to bottom.
Each compact node shows its name, Board lane stripe, doer, and step count.
The lane stripe uses the lane's semantic token colour.
A phase without steps says No steps in the warning colour.
The legend names the Board lanes.
The tooltip and accessible name include the lane and full summary.
A phase with blocks names their roles in order.
Other phases name the Lead.
The step count stays visible when the doer text is truncated.

Forward transitions use solid arrows.
Back transitions use dashed arrows.
Neighbour transitions use short vertical connectors with labels to their right.
Most node gaps are 40 pixels.
Parallel neighbour transitions receive separate arrows and label lines.
Other forward transitions arc to the right of their column.
Back transitions arc to the left.
Each arc has its own track at a pitch of 16 pixels.
Shorter arcs take the inner tracks.
The endpoints spread across the side edge of each node.
Horizontal labels sit beside the vertical runs near their midpoints.
Coincident labels spread by one line to stay separate.
Masks interrupt crossing lines before they reach another label.
Long labels end with an ellipsis.
Accessible transition names retain their full labels and paths.
Transitions between columns use horizontal connectors at the source height.
A person glyph identifies a transition moved by you.
An agent glyph identifies a transition moved by the agent.
A lock identifies a check that must pass first.
The legend explains these glyphs and line styles.
A sprint return from the last phase to the first carries Next sprint.
The sprint column ends with Repeats each sprint.
All transitions remain present.
A column with more than eight back transitions dims those transitions to 40 percent.
The hovered or selected phase's connected transitions retain their full strength.
The diagram opens at Fit and follows pane resizing until a zoom control is used.
Fit never reduces the scale below 70 percent.
The demo fits beside the panel at 1440 × 900 pixels.
When the columns cannot fit side by side, the sprint column stacks below the project column.
The stacked diagram scrolls vertically at 100 percent.
Oversized diagrams scroll inside the editor.

Selecting a phase opens its fields in the side panel.
“What the lead is told” opens as a numbered list of the phase's steps.
A parsed row shows its path and optional action on separate lines.
A question glyph identifies a question step.
Other lines remain plain text rows.
Edit text opens the existing raw editor with its help and size meter.
Done returns to the list.
Viewing the parsed list never changes the stored text.
Its help explains that the server sends this message with the transitions and loop settings when work enters the phase.
The shared code editor grows with its text from a minimum of six lines.
Blocks and Transitions out follow the instructions.
Each outgoing row selects its transition.
Delete phase sits at the bottom.
Selecting a transition opens its label, From phase, To phase, and Rules.
Rule rows name Who moves it and Must pass first.
Each check has its plain meaning beneath it.
Add rule opens a dialog with those two types followed by the chosen form.
Edits change the draft immediately.
Problems mark their phase or transition in the warning colour.
The selected panel shows the actionable message.
The problems list remains a closable panel beneath the toolbar.

Without a selection, the side panel shows Workflow details.
It contains the name, repositories using the workflow, Loop settings, and History.
Loop settings and History have no separate tabs.
The shipped workflow remains read only.
Its copy action creates an editable override.

The owner approved the next-step picker on 2026-12-13.
Each phase has a plus button on its bottom edge.
The selected phase always shows its plus button.
Other phases show it on hover or keyboard focus.
Each forward neighbour transition has an insertion plus beside its label.
Clicking a plus opens a searchable picker in the canvas.
The picker shifts or flips to remain inside the canvas.
Suggested next lists up to three phases from the shipped workflow.
Each phase choice names its lane, doer, step count, and purpose.
Existing names are skipped unless the template points back to that phase.
A node's picker also offers Builder, Test writer, Reviewer, and Team lead blocks.
Existing phases and a blank phase follow the suggestions.
Search reaches every existing phase.
The empty search shows at most five existing phases.
The list scrolls within 360 pixels.
Arrow keys move through the choices.
Enter picks a choice.
Escape closes the picker and returns focus to its plus.

Dragging from a node's plus draws a live line.
The phase beneath the pointer is highlighted.
A drop on a phase creates and selects the transition.
It opens Why it moves on with the transition's label, actor, and check.
A drop on empty canvas leaves a provisional Select step node and the same picker.
Escape or a click outside removes that provisional node without changing the draft.
A drag shorter than six pixels opens the click picker.
A template choice adds its steps and blocks after the source in the same column.
The connecting transition inherits the shipped move's label, actor, and check when available.
Other new transitions use the source name followed by done.
An insertion preserves the old transition's rules on the first replacement transition.
The second replacement leads from the inserted phase to the old destination.
A worker choice selects the block and focuses its empty steps.
A blank phase choice focuses its name.
The panel describes the addition with an Undo button until the next edit.
Undo restores the draft before that single addition.
Nothing is saved until Save.

Add phase opens the same picker from the toolbar.
Its column selector sets the source to the last phase of that column.
Add transition retains its From phase and To phase popover.
Each diagram phase, its plus, and its outgoing transitions are keyboard buttons in file order.
Each outgoing insertion plus follows those transitions.
Enter or Space selects a phase or transition and focuses its panel.
Escape returns focus to the originating button.

Text retains the grouped phase navigator and detail pane.
It includes the same phase fields and transition panel.
Below 860 pixels, Text is the only view.
Selecting a phase opens the detail sheet.
Close details returns to the navigator.
A changed draft has a bottom save bar above the phone's safe area.
The instructions editor uses the phone input font size.
Long navigator names wrap.
Each navigator phase offers Add phase after this.
Its picker opens as a sheet with the same choices and keyboard behavior.

The sample and a connected server use the same screens and contract.
The four deployment modes use the same routes and scope precedence.
Workflow editing has no machine selector.
Project “Workflow” settings retain their per-project controls.

“Agent files” has pages at the global, repository, and project levels.
A page can show instructions, harness documents, skills, history, and
restart controls for changed agents. The global page also has secrets
and roles. Repository file changes can require approval before those
files are used.

## Files and machine worktrees

“Files” opens the directory and file detail for the selected checkout.
It shares its checkout choice with Git. A file can open in a code or
supported preview view. The open file can show its path. A back
control returns to the list on a narrow viewport.

On a connected server, Machines also has a “Worktrees” section. Its
table has Machine, Agent, Project, Branch, and Worktree. An agent link
opens its project conversation or repository. Each expanded machine
row covers its own worktrees and agents.

## The shared client folder picker, set on 2026-12-08

“Add folder”, the clone destination, and the add-repository dialogs use one folder picker.
It browses the selected client's machine from its workspace or home folder.
Personal needs no choice of machine when only one is available.
A server installation offers the machines that the person may use.
The chosen machine stays selected when it disconnects.

The picker shows breadcrumbs, “Up”, and each child folder with a Git marker when appropriate.
Hidden folders start off and have a toggle.
A typed path navigates with “Go” or Enter.
“Add this folder” chooses the opened folder after its listing succeeds.
A cut list explains the 1,000-folder limit.
Refusals and disconnects have visible explanations.
A missing path says that nothing exists there, and a file says that it is not a folder.
The picker fills the phone screen.

## Add-ons, a Home people build, and fonts, set on 2026-12-14

The design is `docs/specs/2026-12-14-addons-home-and-fonts-ui.md`. The
mock is `design/builds/addons-and-home/mock.html`, and the references
are `design/references/addons-and-home.md`. Where this section and an
earlier one disagree about Home or the first run, this section holds.

### Add-ons

The word on screen is “Add-ons”. The kinds are Control, Voice, Widget
and Dashboard. The first run has an “Add-ons” step between Repositories
and Done, and nothing is on before the person chooses. The page is in
Settings after Harnesses, with a second link in the sidebar’s foot. An
add-on can need another, and adding it turns on what it needs.

An add-on made in the Studio repository says “Built in” where others
say “by” and a name. ChatGPT Live voice is built in but not installed
by default; it stays in the list people add from. Words that say an
add-on needs another carry a warning triangle in `--color-warn`.

### Home

Home holds command centers as tabs. “Default” answers “What needs me
and when”. No widget is fixed: a person may move, resize or remove any
of them. Widgets come in Small, Medium and Large on a grid of four
columns. “Arrange” offers a handle to drag, a corner to resize, and
buttons that do the same.

### Words under a title

A screen or section title has one sentence under it at most. A fact
appears once on a screen.

### Fonts

Appearance has a “Fonts” group. The terminal and code font is a name
that leads the font stack, and JetBrains Mono follows it.
