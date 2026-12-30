# User flows of the website

This document lists how the owner moves between the screens of the website.
It has three uses.
It says where a Back button belongs.
It is the index of the flows that the browser tests will cover.
It tells a builder which control opens which address.

It describes the website in `src/client/ui/` as it was at the end of 2026-11-23.
It was made by reading every link in the code.
The flows marked "walked" were also tried in a browser.
The Models routes below were added on 2026-12-08.
The Architecture page, its place in the address and the line of a file were
added on 2026-12-15.
On 2026-12-28 the addresses were compared with the router of the interface and
corrected. The walked flows remain a record of their date.
Studio removed the mock server and the sample data on 2026-12-23.

## The four kinds of move

Every move between two addresses is one of four kinds.
The kind decides whether the screen the owner lands on shows Back.

1. **Switch.** The owner picks a place from a standing list of places.
   The row of views, the sidebar, the path in the top bar and a row of
   sub-tabs are such lists.
   The list is still there after the move, so one click returns.
   A switch shows no Back.
2. **Choice.** The owner picks one item inside a view, and the view shows it
   beside its list.
   A file in the tree, a run in the list of runs and a question in the list of
   questions are choices.
   A choice shows no Back.
   A choice takes the place of the last choice in the browser's history.
3. **Open inside.** An item of a view opens on a page of its own, and the list
   it came from is gone from sight.
   A sprint opened from the board is the example.
   The page shows Back.
4. **Link.** A reference inside one view, or inside the conversation, opens
   another view.
   A file name in a question is the example.
   The view the owner lands on shows Back.

## What Back does

- Back returns to the address the owner came from. It never goes to a parent.
- Back names the view it returns to, such as "Actions".
- Back is the first thing in the header of the view the owner landed on.
- Back shows only after a move of kind 3 or 4.
- The view it returns to opens on the same choice as before, when that view
  keeps its choice in the address.
- Back holds after a reload. A new browser tab opened on an address has no Back.
- An address typed by hand is not a link, so it shows no Back.
- Status, the message board and the end result are pages of one view. A move
  among them shows no Back, because their sub-tabs return.

## The screens and their addresses

Every address starts after the `#` of the website's address.

Inside a project, `/p/<project>/` and then:

- `board`: the board. Its sub-tabs are `board/<view>`.
- `sprint/<sprint>`: one sprint. Its tabs are `sprint/<sprint>/<tab>`.
- `sprint/<sprint>/tasks/<task>`: one task, inside its sprint.
- `questions`: the list of questions.
- `questions/<question>`: one question, beside the list.
- `status`: the Status view, on its Overview page. `status/review` is its Reviews page.
- `message-board/<channel>`: one channel. `?t=<post>` opens one thread. It has
  its own tab, Messages, in the row of views.
- `end-result`: the end result. In an import it moves to `deliverables`, which
  is the Deliverables tab of an import.
- `center`: the command center.
- `chats` and `chats/<chat>`: the chats of the project.
- `agents`: the agents of the project.
- `actions`: the Actions view. `?action=<file>&run=<run>` is its choice.
- `design` opens OpenPencil inside Studio. The old address `mocks` opens it too.
- `design/file` opens the repository drawing. A category and an item after
  `design/file` open the corresponding section of “Design details”.
- `design/screens` opens the recorded mockups under Previews.
- `design/changes`, `design/components` and `design/data` open the other
  recorded sources under Previews.
- `design/screen/<screen>` opens one recorded mockup.
- `design/browser`: the browser tab of the desktop.
- `design/previews`: the running product. `?show=<preview>&size=<size>` is its
  choice. An old address `design/browser?show=<preview>` opens it.
- `design/architecture`: the Architecture page. The old address `map` opens it.
  Its query keeps the place of the reader, and the section "The Architecture
  page" below lists its parts.
- `files?f=<path>`: the Files view with one file open.
  On a server the address also names the checkout, as
  `files?checkout=<checkout>&f=<path>`.
  `&line=<number>` opens the file at that line, counted from 1. The page
  scrolls to the line and marks it until the cursor moves.
  A number below 1, or text that is not a number, is ignored.
  A line after the end of the file opens the file and marks nothing.
- `git`: the Git view.
- `settings`, `settings/agents`, `settings/models`, `settings/workflow`, `settings/previews` and
  `settings/agent-files`: the General, Agents, Models, Workflow, Previews and Agent files pages
  of Settings.
- `conversation/<agent>`: another agent's thread, in the conversation's column.
- `team/<team>`: one team's page.

Outside a project:

- `home`, `projects`, `machines`, `harnesses`, `usage`, `notifications`,
  `workflows` and `settings`. The old addresses `subscriptions` and
  `home/projects` move to `harnesses` and `projects`.
- `r/<repository>` and `r/<repository>/design/...`.
- `r/<repository>/settings/models`: the repository's Models page.
- `r/<repository>/settings/agent-files` and `r/<repository>/settings/import`:
  the agent files and the import of the repository.
- `r/<repository>/actions` and `r/<repository>/tests`: its actions and tests.
- `settings?section=models`: the service's Models page.
- `setup`: the guided first run, whose Models step follows Agents.
- `workflows/<kind>/<place>/<identifier>/<view>`: the full-width workflow editor.
  A kind is `flow` or `agent`.
  A place is `shipped`, `global`, or `repo:<repository>`.
  The views of a workflow are `diagram`, `text`, `agents` and `steps`.
  The query can select `phase`, `block`, `transition`, `version`, or `details`.

## Switches, which show no Back

- The row of views of a project.
- The sidebar: its pages, its repositories, its projects, its teams and its agents.
- The path in the top bar.
- The sub-tabs of Status: Overview, Reviews, End result, Finished, Message board.
- On 2026-12-30 the owner put Design back behind Board in the repository and import rows, and behind Actions in the project row.
  In every deployment mode, Design shows the available tabs in this order —
  OpenPencil, Previews, Architecture, Browser. Only the desktop has Browser.
  Switching tabs within Design keeps the open drawing and its unsaved edits.
  A project opens its recorded drawing. A repository opens its own design file.
- The sub-tabs of the board and of Settings.
- The tabs of a sprint. A tab also takes the place of the last one in the
  browser's history.

## How each screen is reached

Each entry names the screen, then every control that opens it.
"Back: built" means the screen shows Back today.

### Models in setup and Settings

The owner decided on 2026-12-08 that the guided order is the path,
Agents, Models, Repositories and Done. On 2026-12-14 the step Add-ons
came between Repositories and Done. Continue or Skip for now on
Agents opens Models. Back on Models returns to Agents with the draft.
Back on Repositories returns to Models. The step rail is an in-page
move rather than a separate address for each step.

Models in service, project and repository Settings is a section switch.
It has the surrounding Settings navigation rather than a guided Back
button. “Preview in project” stays in repository Settings. It changes
the preview without changing the editing scope. Leaving with an unsaved
draft or unapplied ladder edit requires a discard decision.

All four deployment modes use these same routes. Modes with several runners
offer a machine constraint within Models. Changing that constraint
updates availability without navigating to another scope.

### Workflows and the workflow editor

The owner approved these routes on 2026-12-11.
Workflows is a section switch inside Settings.
Opening a workflow row opens its full-width editor.
The Workflows breadcrumb returns to the list.
The Settings breadcrumb returns to Settings.
The editor hides the Settings navigation column.

The owner approved the diagram editor on 2026-12-12.
Diagram and Text switch views of one draft.
Selecting a phase, block, or transition records that selection in the query.
Browser Back returns through these selections.
Workflow details opens the shared panel with Loop settings and History.
On a phone, Text is the only view.
Selecting a phase opens its detail sheet.
Close details returns to the navigator.
The former phases address opens Text.
The former map address opens Diagram.
The former settings and history addresses open Workflow details.

A link from a project's Workflow settings opens the Workflows list.
The existing project navigation returns to the project's settings.
An older workflow version opens as an unsaved draft in the editor.
Copying a workflow opens the new place's editor.
Deleting an override returns to the list.
Leaving an unsaved editor asks before discarding its draft.
All four deployment modes use these same moves.

### A file in the Files view

Back: built.

- Link: the file name of an action, in the rail of the Actions view.
- Link: a file name in the references of a question.
- Choice: a file in the tree of the Files view.
- Switch: "Files" in the row of views.

### A file at a line, from Architecture

Back: not built. The Back of the browser returns to Architecture at the same
place, because the place is in the address.

The owner decided on 2026-12-15 that every statement of the graph names its
evidence, and that the evidence opens the source.
The link is `files?checkout=<checkout>&f=<path>&line=<number>` under the
repository, and the checkout is the one that the graph was drawn from.

- Link: a line of evidence in the details of an item, on Architecture.
- Link: "Open source" in the details of a file or of a definition.
- Link: a line of evidence in the details of a link between two cards.
- Link: a line of evidence under a step of a flow.

The four deployment modes use the same link.
The file is read from the runner that holds the checkout.
When that runner is offline, the Files view says so, and the graph stays
readable on Architecture.

### The Architecture page

Back: none. It is reached by a switch, and every move inside it is a choice.

The owner decided on 2026-12-15 that Architecture opens on demand.
Opening the page reads the saved state of the repository and nothing else.
An analysis starts only when a person presses Start, Retry or
"Start the refresh" on this page.
No other page asks the server about Architecture.

- Switch: "Architecture" in the sub-tabs of Design, of a project and of a
  repository. A project shows the Architecture of its repository.
- Switch: the old address `map`.

The page has four states, and the server decides which one shows.
The address is the same for all four.

- No graph and no job: the start panel. It names the checkout, the files and
  the cost before anything starts.
- A job is running and no graph is saved: the progress of the job, with Cancel.
  A reload returns to the same job.
- A job was cancelled or failed and no graph is saved: the reason, with Retry.
- A graph is saved: the board. A refresh runs in one line above the board,
  and the saved graph stays readable until the new graph takes its place.

On the board every move is a choice, and the query of the address keeps it.
A reload, a copied address and the Back of the browser return to the same
place.

- `at=<item>`: the card whose inside the board shows. Without it the board
  shows the system. The breadcrumbs, "Up", the arrow of a card, the Enter key
  on a card and a search result change it.
- `pg=<number>`: the page of cards, counted from 0, for a board with more
  cards than one page holds. "More" and "Previous cards" change it.
- `item=<item>`: the card whose details are open beside the board.
- `from=<item>&to=<item>`: the link whose details are open beside the board.
- `list=<name>`: the list beside the board. The names are the flows, the
  screens, the entry points, the recent changes, the health findings, the
  coverage, the history and the corrections. `list=answer` shows the whole
  text of the answer.
- `flow=<flow>&step=<number>`: the flow that is played, and its step.
- `tour=<number>`: the stop of the tour "Start here".
- `tf=<item>&tt=<item>`: the two ends of a traced path.
- `answer=<answer>&step=<number>`: the answer of the agent that is marked on
  the board, and its item.
- `finding=<finding>`: the health finding whose items the board marks.
- `one=1`: the board holds only the items of the flow or the answer.
- `rw=1`: the board holds the files of the recent work together.
- `hc=0`: the board leaves out the marks of recent changes.
- `ask=1`: the Architecture conversation is open beside the board.
- `hk=<kinds>` and `hs=<statuses>`: the kinds of link and the statuses that
  the filters hide.
- `graph=<graph>`: an older graph from the history. Without it the page shows
  the newest graph.
- `was=<place>`: the place from before a flow, the tour or an answer moved the
  board. "Back to where I was" returns to it.

The moves inside the page:

- Choice: a card. It opens the details. The arrow of the card, or a double
  click, opens the board inside it.
- Choice: a link between two cards. It opens the connections that it stands
  for, each with its evidence.
- Choice: a row of a list. The board goes to the item of the row. On a phone
  the list covers the board, and it closes when a row is picked.
- Choice: a step of a flow, of the tour or of an answer. The board goes to the
  board of that step and marks its card. "Back to where I was" returns to the
  place from before the flow. "Close and stay here" keeps the new place.
- Choice: "Ask". The question goes to the dedicated Architecture conversation
  of the repository, which opens beside the board. The answer is marked on
  the board when it arrives. This conversation is not in the list of chats.
- Choice: "Refresh" in the strip under the title. It opens a small form that
  names what the refresh reads and costs. "Start the refresh" starts the job.

The keyboard makes the same moves.
The Tab key reaches one card of the board.
The arrow keys move between cards, and Home and End go to the first and the
last card.
Enter opens the board inside a card, and Space opens its details.
Escape or Backspace closes the details, and then goes up one board.
The slash key goes to the search.
The plus, minus and zero keys zoom and fit.

The four deployment modes use these same moves.
The analysis runs on the runner that holds the chosen checkout, and the server
keeps the job and the graph.
In a mode with several runners the start panel names the runner of each
checkout, and it does not start on a runner that is offline.
When the runner of the graph is offline, the board, the details, the flows and
the conversation's history still open, and the refresh says why it cannot
start.

### The Git view

Back: built, at the start of the bar that names the worktree.

- Link: "Open in Git" in the header of a changed file, in the Files view.
- Link: "Open in Git" on a task.
- Link: "Git" on a team's page.
- Link: "Open its worktree in Git" in the menu of the conversation. The
  interface does not have this text on 2026-12-28.
- Switch: "Git" in the row of views.

### A sprint

Back: built.

- Open inside: a sprint's card or row on the board.
- Link: a sprint named in the conversation, such as "LS-A01-3".
- Link: a sprint in the list of sprints of the end result.
- Link: a sprint named under "After" in another sprint's header.

### A task

Back: built, in the header of its sprint.

- Open inside: a row of the Tasks tab of its sprint. The task has its own
  Close button, which shows every task again.
- Link: a task named in the conversation, such as "LS-A01-22".
- Link: the task that a question blocks, in the question.
- Link: the task an agent works on, on the agent's page, a team's page and the
  message board.

### One question

Back: built, on a line of its own above the question's title.

- Link: "Open in Questions" on a question in the conversation. The interface
  does not have this text on 2026-12-28.
- Link: "Details" on a question's card in the conversation.
- Link: "Open requests" above the conversation, which opens the list.
- Link: a row of "Needs attention" on Home.
- Link: a row of the bell's menu in the top bar.
- Link: a row of the Notifications page.
- Link: the question named in a post of the message board.
- Choice: a row of the list of questions.

### The end result

Back: built, at the start of the sub-tabs of Status. A project in Define has
no such sub-tabs, so its end result has no Back.

- Link: the statement a question is about, in the question.
- Link: "Statement 3" in a finding of a review round. No Back: the same view.
- Link: the statements on the Status view. No Back: the same view.
- Link: the statement on a task.
- Switch: "End result" in the sub-tabs of Status.

### The Actions view

Back: built.

- Link: the last run on the Status view.
- Link: "Runs" on the Status view.
- Switch: "Actions" in the row of views.
- Choice: an action in the rail, and a run in the list.

### The Reviews page of Status

Back: built, at the start of the sub-tabs of Status. No link from another
view opens this page today, so Back does not show there yet.

- Link: the open round on the Status view. No Back: the same view.
- Link: "Rounds" on the Status view. No Back: the same view.
- Switch: "Reviews" in the sub-tabs of Status.

### Another agent's conversation

Back: built before this work. The thread has its own arrow, which returns to
where the owner came from.

- Link: an agent's name on the Status view, a team's page, the message board,
  the Usage page, the Machines page and the Harnesses page.
- Link: the owner of a task, on the task.
- Link: "Open thread" on a request.
- Switch: an agent in the sidebar.

### A team's page

Back: built, on a line of its own above the team's name.

- Link: the team named on a sprint, on a task and in a review round.
- Link: the team named in the header of its channel on the message board.
- Link: a team in the project's Settings.
- Switch: a team in the sidebar.

### A channel of the message board

Back: built, at the start of the sub-tabs of Status.

- Link: "Team channel" on a team's page and on an agent's page.
- Link: a post shown in the conversation, which opens its thread.
- Choice: a channel in the list of channels.
- Switch: "Message board" in the sub-tabs of Status, and "Messages" in the row
  of views.

### The Design view

Back: built, at the start of the sub-tabs of Design.

- Link: "Open the design" on the board of a project that is in its Design
  stage. The interface does not have this text on 2026-12-28.
- Link: "Design" among the things a phase made, on the Status view.
- Switch: "Design" in the row of views.
- Switch: each of its sub-tabs.
- Choice: a preview and a size on the Previews page.
- Choose a category and an item under “Design details” in OpenPencil.

### One drawn screen of the Design view

Back: built. It takes the place of the arrow named "Screens" after a link
from another view. No such link exists today, so the arrow to the list of
screens is what shows.

- Open inside: a row of the list of screens.
- Link: a screen named in a review of the design. No Back: the same view.

### The Previews page of Design, from a preview in Settings

Back: built, at the start of the sub-tabs of Design.

- Link: the state of a preview, on the Previews page of Settings.

### A worktree in Files and in Git

No address: the choice is kept for the project, not in the address.

- Choice: the branch at the top of the side column of Files.
- Choice: the worktree at the start of the bar of Git.

### The board, the list of questions, Status and Settings

These need no Back.
Each is reached by a switch.
A project opened from Home, from "All projects" or from the Machines page
lands on its first view, and the sidebar returns from there.

## The index of flows

Each flow has a start, the moves, and the place Back returns to.
"Walked" means it was tried in a browser on 2026-11-23, in Chromium.

- **F-01. From an action to its file, and back.** Start on Actions. Choose an
  action and a run. Follow the file name in the rail. Back returns to Actions
  with the same action and run. Walked.
- **F-02. From a question to a file it refers to, and back.** Start on one
  question. Follow a file name in its references. Back returns to the
  question. Walked.
- **F-03. From the conversation to a question, and back.** Start on any view.
  Follow a question in the conversation. Back returns to the view. Walked
  from Git.
- **F-04. From Home to a question, and back.** Start on Home. Follow a row of
  "Needs attention". Back returns to Home. Walked.
- **F-05. From the board into a sprint, and back.** Start on the board. Open a
  sprint. Back returns to the board. Walked.
- **F-06. From a sprint into a task, and out.** Start on a sprint. Open a
  task. The task's Close button shows every task again. Walked.
- **F-07. From a name in the conversation to a sprint, and back.** Start on
  any view. Follow a sprint named in the conversation. Back returns to the
  view. Walked from Actions.
- **F-08. From a question to the task it blocks, and back.** Start on one
  question. Follow the task. Back returns to the question. Walked.
- **F-09. From a file to Git, and back.** Start on a changed file. Follow
  "Open in Git". Back returns to the file. Walked.
- **F-10. From a task to Git, and back.** Start on a task. Follow "Open in
  Git". Back returns to the task. Walked.
- **F-11. From Status to the last run, and back.** Start on Status. Follow the
  last run. Back returns to Status. Walked.
- **F-12. From a review round to a statement.** Start on Reviews.
  Follow "Statement 3". The end result shows no Back, and the sub-tab
  "Reviews" returns. Walked.
- **F-13. From an agent's name to its thread, and back.** Start on any view.
  Follow an agent's name. The thread's arrow returns to the view. Walked
  from Status.
- **F-14. From the message board to a team, and back.** Start on a team's
  channel. Follow the team's name. Back returns to the channel. Walked.
- **F-15. From a team to its channel, and back.** Start on a team's page.
  Follow "Team channel". Back returns to the team. Walked.
- **F-16. From Design into a drawn screen, and out.** Open the recorded
  mockups under Previews and choose a screen. The arrow "Screens" returns to the list. Walked.
- **F-17. A switch shows no Back.** Move through the row of views and the
  sub-tabs of Status. No view shows Back. Walked.
- **F-18. A choice keeps Back.** After F-01, choose another file in the tree.
  Back still returns to Actions. Walked.
- **F-19. A reload keeps Back.** After F-01, reload the page. Back still
  returns to Actions. Walked.
- **F-20. A new tab has no Back.** Open a file's address in a new tab. The
  header shows no Back. Walked.
- **F-21. A typed address has no Back.** Click something that opens nothing,
  wait, then type a file's address. The header shows no Back. Walked.
- **F-22. An old address opens the new page.** Type the address `mocks`, then
  the address `map`. The first opens Design. The second opens Architecture.
  Walked.
- **F-23. The running product, stopped and run again.** Start on Browser.
  Choose Phone. Press Stop, then Run. The product shows again, and the address
  that was open before Stop no longer answers. Walked, against the mock server.
- **F-24. A choice in Design keeps the browser's history short.** In OpenPencil,
  pick a category under “Design details”. In Previews, pick another size. The browser's
  history does not grow. Walked.
- **F-26. A preview is added, changed and removed.** Start on the Previews page
  of Settings. Add a preview. Change the command of one that runs: it stops.
  Give one the name of another: the name is put back. Remove the new one.
  Browser lists the same previews. Walked, on sample data and against the
  mock server.
- **F-27. Full access is confirmed.** Start on the Agents page of Settings.
  Choose "Full access". A dialog asks, and Escape leaves the choice as it was.
  Walked.
- **F-25. From Status into Design, and back.** Start on Status. Follow
  "Design" among the things a phase made. Back returns to Status. Not walked.
- **F-28. A project opens on its command center.** Follow a project in the
  sidebar. The command center shows. Follow a row of "Open requests": its question
  opens. Go back, and follow "Active agents" to Status. Walked.
- **F-29. A widget is hidden.** On the command center open "Widgets" and take
  "Usage" off. Reload the page. "Usage" is still hidden. Walked.
- **F-30. A repository and its agent.** Follow a repository in the sidebar.
  Its command center shows, with the repository agent on the left. Open
  Design, then Browser: the product of the main checkout shows. Open Files and
  Git: both show the base branch. Walked, on sample data.
- **F-32. A message to a build lead.** On the board, open the arrow beside
  "Project lead" and choose "Build lead · Shell". Its thread takes the
  conversation's place. Send a message: the lead answers. Open Git: the same
  lead is still beside it. Choose "Project lead" to go back. Walked.
- **F-33. The widgets are arranged.** On the command center open "Widgets" and
  choose "Arrange the widgets". Move "Checks" earlier, make "Progress" two
  columns wide, hide "Usage", and press "Done". Reload: the arrangement is
  kept. "Reset layout" restores it. Walked.
- **F-34. An older version of a workflow comes back.** On Workflows, copy the
  shipped workflow into a repository. Change it and save version 2.
  Another editor saves version 3. Reload, open Workflow details and its History section, and open version 1
  in the editor. Save its draft as version 4. Walked on 2026-12-11, against
  the browser fixture on desktop and phone.
- **F-35. A repository is added and set up.** Press the plus beside
  "Repositories". Paste `git@github.com:acme/storefront.git` and press "Add".
  The repository's page says it is tracked and on no machine. Press "Set up on
  Workstation". The repository agent's conversation opens beside the command
  center. Walked, on sample data.
- **F-36. A repository is added from GitHub.** In "Add a repository" press
  "Connect GitHub", choose an account, and press "Add" on a row. Walked, on
  sample data.
- **F-37. A terminal outside a project.** On Home press "Terminal". Choose
  `lgtm-studio` under "Open a terminal in". The terminal opens under Home, in
  the main checkout on Workstation. On a repository's page, Control and the
  backtick key open its terminal with no question. Walked.
- **F-38. The board of a repository.** Open `lgtm-studio` and press "Board".
  The sprints of all its projects are in the lanes, and each card names its
  project. Choose "Agent console" under "Project". Open a card, and press
  Back. The board returns with the filter kept. Walked.
- **F-39. The drawn screens of a repository.** Open `lgtm-studio` and press
  "Design", then choose the recorded mockups in Previews. The six screens of the main checkout are listed. "Request" names
  "Phone companion" under "Changing in". Open "Request", and follow "Phone
  companion" to that project's drawing of it. Walked.
- **F-40. Architecture starts nothing by itself.** Open Home, then a
  repository's command center, Files, Board and Settings. Open Design while
  another sub-tab shows. No call goes to the Architecture service and no job
  exists. Open Architecture: the page makes one call, which follows the saved
  state, and the start panel shows. Walked on 2026-12-15, against the sample
  server, on desktop and phone.
- **F-41. An analysis is started, reloaded, and cannot start twice.** On the
  start panel choose the checkout, read the estimate and press Start. The
  progress shows. Reload: the same job shows. A second Start is answered with
  the running job. When the job ends, the system view takes the panel's place.
  Walked on 2026-12-15, against the sample server, on desktop and phone.
- **F-42. An analysis is cancelled, and a failed one is tried again.** Press
  Cancel while the job runs: the page says that it was cancelled, and no graph
  is saved. Start a job that fails: the page says why. Retry starts one new
  job. Walked on 2026-12-15, against the sample server, on desktop and phone.
- **F-43. From the system to a definition, and back.** On the system view open
  "Website", then "Calls to the server", then the file "Import requests".
  Its definitions are the cards. Open the details of one: its evidence names
  the file and the line. The breadcrumbs and "Up" return to the system.
  Walked on 2026-12-15, against the sample server, on desktop and phone.
- **F-44. A flow across a process boundary, to the source and back.** Open
  "Flows" and choose "Approve an import". Step to the third step: the strip
  says that the step crosses from Website to Server, and the board marks the
  address of the server. Reload: the same step shows. Follow the evidence: the
  Files view opens the file at line 50 and marks it. The Back of the browser
  returns to the same step. Walked on 2026-12-15, against the sample server,
  on desktop and phone.
- **F-45. A question to the Architecture agent.** Type a question and press
  "Ask". The Architecture conversation opens beside the board with the
  question in it. When the agent answers, the answer shows above the board as
  a walkthrough, and its first item is marked. Hiding the conversation keeps
  the answer. Walked on 2026-12-15, against the sample server, on desktop and
  phone.
- **F-46. The graph opens again without a new job.** Open Architecture of a
  repository that has a graph. The system view shows. Go to the board and
  back, and reload. No job starts, and the page only reads. Walked on
  2026-12-15, against the sample server, on desktop and phone.
- **F-47. A refresh after a change.** Change files in the checkout. The strip
  says that the checkout moved, and "Which files" lists them. Press "Refresh",
  then "Start the refresh". The job runs in one line while the old graph stays
  readable. The new graph takes its place, and "Recent changes" in "Lists"
  names the files. Walked on 2026-12-15, against the sample server, on desktop
  and phone.
- **F-48. The runner of the graph is offline.** Take the runner offline. The
  strip says so. Boards and details still open, also after a reload. The
  refresh form says why it cannot start, and its button is disabled. Walked
  on 2026-12-15, against the sample server, on desktop and phone.
- **F-49. A large area stays in pages.** Open a folder with 130 files. The
  board shows 48 cards and "Page 1 of 3". "More" shows the next page, and a
  reload stays on it. A definition that 130 files use shows twelve of them
  and counts the rest. Walked on 2026-12-15, against the sample server, on
  desktop and phone.
- **F-50. Architecture by the keyboard alone.** Reach a card with the Tab key.
  Move with the arrow keys. Enter opens a card, Space opens its details, and
  Escape closes them and goes up. The slash key reaches the search, and Enter
  on a result goes to its board. Walked on 2026-12-15, against the sample
  server, on desktop and phone.
- **F-51. Two repositories keep their own graphs.** Draw one repository. Open
  Architecture of another: its start panel shows. A read of the first graph
  under the second repository is refused. Walked on 2026-12-15, against the
  sample server, on desktop and phone.
- **F-31. A goal becomes a project.** On a repository's command center, press
  "New project" on a goal that has none. The new project dialog opens with
  the goal filled in. Walked as far as the dialog.

## What this document does not cover

- The pages outside a project were read for their links into a project only.
  The moves among them are not listed.
- A repository's design file is listed only as far as F-30 opens it.
- The sign-in, the first run and the Connect screen are not listed.
- The dialogs and the menus that change data are not listed. They do not move
  the owner to another address.
- The older layout in the same code, used when the live engine is on, is not
  listed.
- A phone is not covered, except for the Architecture page, whose flows F-40
  to F-51 were also walked at the width of a phone. On a phone a list and its
  item are two pages, so a choice there is an "open inside".
- The corrections, the export, the history and the traced path of the
  Architecture page are listed by their part of the address only. Their flows
  were not walked in a browser.
