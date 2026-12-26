# The rest of the website: part 9 of stage 2

This document is a design.
It is part 9 of stage 2 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `1d6ac963`, after the five parts of stage 1 were built, and it was not reviewed.
The owner decided on 2026-12-06 (issue 1635) that work is sized low, medium or high by a task's complexity, that a task has no points and a lead has no cap of points, and that the reviewer's role holds the table of what a grade means; where this document describes points of a task or a cap, it records what was true before that decision.
The part makes real, on the Go server, the screens that the website already shows with sample data: Files, Git, the terminals, Actions, the workflow editor, the Design view, the settings of the service and of a project, the notifications and the first run.

It builds on the designs of stage 1 in `docs/specs/2026-12-01-*-design.md` and on the designs of parts 6 and 8 in `docs/specs/2026-12-02-*-design.md`.
"The survival design" is part 1, "the permissions design" is part 2, "the loop design" is part 3, "the usage design" is part 4, "the repositories design" is part 5, "the sign-in design" is part 6, and "the extras design" is part 8.

## Words used in this design

- **A checkout** is a folder with a Git working tree that the server knows. It is the main checkout of a repository, which is a folder record of sprint 4, or the worktree of an agent: a project lead, a team lead or a worker.
- **A machine call** is a request that the server sends to a machine on the service stream, which is new in this part. A machine call is not a command. It is answered at once, and nothing of it is stored.
- **A frame** is an address at which the website shows a page that an agent or a running product made. The page never shares the website's origin.
- **A display port** is a port of the server that serves exactly one open frame.

## Why this part exists

The owner ordered stage 2 on 2026-12-01, and this part is ninth in that order.
On the same day the owner sorted the 82 lines of `docs/website-checklist.md` that no design named, and kept 80 of them.
A kept line that builds on no other part belongs to this part, with the terminals.

On the Go server today, the views Files, Git, Actions and Design of a project say that they are not connected yet.
The same holds for the views of a repository other than its Command center and Board.
The Terminal entry of the sidebar is hidden on the Go server since sprint 10.
Every section of Settings except Appearance, Machines, Harnesses, Connections and the standing rules says that it is not connected, and so do Workflows and the first run.

### The lines of this part, and the sprint that makes each real

The checklist counts 87 lines for this part, and sprint I adds 9 lines that no design owned, by the owner's decision of 2026-12-02 that the mock's screens are decided.
The line of email notifications is not built, by the owner's decision of 2026-12-02 that notifications use only ntfy for now.
The owner added two things to Files on 2026-12-02: sprint A creates, renames and deletes files, and sprint J adds labels on files.
The line "See current checks, workflow gates, and fix sprints with their reasons and progress" belongs to part 3, but its checks wait for the Actions of this part, so it is listed here too.
The ten sprints are described under "The sprints" below.

| Group | Line | Sprint |
|---|---|---|
| Files | Choose a worktree and browse or search its files and folders. | A |
| Files | See changed, unsaved, read-only, and offline states for files. | A |
| Files | Open text or images and see file metadata or the binary-file notice. | A |
| Files | Edit and save a text file in a writable checkout. | A |
| Files | Commit a saved changed file with a commit message. | A |
| Files | Request a file download. | A |
| Git | Choose a checkout and see its branch, machine, owner, and ahead or behind counts. | A |
| Git | See whether a project branch is merged and how the merge was delivered. | A |
| Git | See staged and unstaged changes, file status, and line counts. | A |
| Git | Read changed lines in unified or split view. | A |
| Git | Stage or unstage one file or all files. | A |
| Git | Discard one file’s unstaged changes or all unstaged changes. | A |
| Git | Generate a commit message from staged changes or enter one yourself, then commit. | A for the commit, B for the generated message |
| Git | Inspect commit history, authors, refs, changed files, and diffs. | A |
| Git | Update a worktree from its base branch. | A |
| Git | Integrate a team branch into its parent and see any blockers. | A |
| Git | See conflicted files and compare your version, the base, their version, and the result. | A |
| Git | Choose a resolution for a conflict, mark a file resolved, then continue or abort the merge. | A |
| Git | Prepare a project merge review with test, review, and change evidence. | F |
| Machines | Change the displayed machine’s agent limit. | B |
| Settings | Set the default policy for removing agent credits from merges. | B |
| Settings | Set a public address behind a secure proxy or see port-forwarding instructions. | B |
| Settings | Choose whose identity appears on pushes and pull requests, with a project override. | B |
| Settings | Choose the model for Git messages and see examples and title constraints. | B |
| Settings | See service version, status, data folder, number of machines, and licence. | B |
| Settings | Check for an update or request a service restart. | B |
| Project settings | Rename a project or change its goal. | B |
| Project settings | Archive a project or restore it to the active list. | B |
| Project settings | Delete an archived project and its associated work from the visible lists. | B |
| Project settings | Configure project agent review and its round and point limits. | B |
| Project settings | Set whether eligible fix sprints merge automatically and whether merges remove agent credits. | B |
| Terminals | Open or close a terminal beside the project or repository, or choose a repository or machine elsewhere. | C |
| Terminals | Create, switch, rename, or close terminal sessions in available worktrees. | C |
| Terminals | See the shell prompt, directory, branch, running command, and output. | C |
| Terminals | Run sample shell, file, Git, harness, and test commands and interrupt a running command. | C |
| Terminals | Use command history, completion, clipboard input, and phone keys. | C |
| Terminals | Open and edit a sample file in the simulated terminal editor. | C |
| Terminals | Paste a command from an agent’s message into the project terminal. | C |
| Terminals | Change terminal text size, copy output, or clear scrollback. | C |
| Terminals | Watch a read-only session, take it over, or reconnect a lost session. | C |
| Settings | Set the project terminal preference for the service. | C |
| Settings | Enable stall detection and set when assigned work, workers, or leads count as stalled. | D |
| Settings | Set automatic nudges and the number of stalls before replacing a worker. | D |
| Settings | Set capacity wait and retry limits, crash retries, and idle-team shutdown. | D |
| Settings | Choose the workflow override folder and see repository override precedence. | D |
| Settings | Set default test-first work, agent review, and review rounds. | D |
| Workflows | Browse workflow definitions, their scope, and their phase and block diagrams. | D |
| Workflows | Clone a workflow as a repository or service-wide override. | D |
| Workflows | Add, rename, reorder, or remove phases and blocks, and set each block’s role and steps. | D |
| Workflows | Add or remove moves and their conditions between workflow blocks. | D |
| Workflows | Edit a workflow’s settings and see validation errors before saving. | D |
| Workflows | Save a workflow version, discard edits, or restore a past version. | D |
| Workflows | Delete a workflow override. | D |
| Notifications | Set up or enable phone notifications through ntfy, manage its token, and send a test. | E |
| Notifications | Set up or enable email notifications, manage mail credentials, and send a test. | Not built: email is later, by the owner's decision of 2026-12-02 |
| Notifications | Choose the events that trigger notifications. | E |
| Notifications | Set quiet hours and choose whether urgent alerts bypass them. | E |
| Notifications | Retry delivery of a failed notification. | E |
| Notifications | See notification delivery history and open related work or mark notifications read. | E |
| Notifications | Accept the invitation to set up phone alerts or dismiss it. | E |
| First run | Choose or enter the first repository folder and see its branch and remote. | E |
| First run | Enter the first project goal and choose a model for Git messages. | E |
| Actions | See the failed-full-run indicator and filter or select past runs by action. | F |
| Actions | Run a check, build, or full test action and see it progress. | F |
| Actions | Inspect run outcomes, commit, timing, test counts, jobs, steps, and logs. | F |
| Actions | Open an action definition in Files. | F |
| Project settings | Configure project tests and the commands used for a check and a full run. | F |
| Status | See current checks, workflow gates, and fix sprints with their reasons and progress. | F for the checks |
| Design | Choose a preview and see its state, command, branch, machine, port, or error. | G |
| Design | Start or stop a product preview. | G |
| Design | View a running preview in a frame, reload it, or open it in a new tab when available. | G |
| Project settings | See configured previews and open one in Browser. | G |
| Project settings | Add or edit a preview’s name, command, port, and machine. | G |
| Project settings | Remove a preview definition. | G |
| Architecture map | See the current codebase diagram, build time, and any loading or failure state. | G |
| Architecture map | Draw the initial diagram or update the existing one. | G |
| Design | See mockup thumbnails, revisions, approval status, and unseen changes. | H |
| Design | See which projects are changing a screen in the repository’s main design. | H |
| Design | Open a mockup, step through screens, and compare phone and desktop views. | H |
| Design | Read comments and send feedback on a mockup or the whole design. | H |
| Design | Approve a screen or approve the whole design and advance to planning. | H |
| Design | Open a mockup or the repository design file in OpenPencil. | H |
| Design | Compare previous and revised mockups and mark changes as seen. | H |
| Design | See mockup components, their visual examples, and the screens that use them. | H |
| Design | Filter mockup fields by schema match and see sample values and usage. | H |
| Design | Create a repository design file and see its path and last change. | H |
| Design | Browse screen flows and inspect frames for different product states. | H |
| Design | Browse component variants and compare design values with the website’s palette, type, space, shape, motion, and icons. | H |
| Requests | Accept a recommendation from a request card. | I |
| Requests | See a request's recommendation, evidence, source and blocked work. | I |
| Requests | Requests attached to a sprint. | I |
| End result | A statement's related questions. | I |
| Settings | Default workspace folder, permissions and message visibility in Settings. | I |
| Project settings | A project's machine for new runs. | I |
| Project settings | When the lead may plan or start, and a grant. | I |
| Messages | Team-specific need-to-know visibility. | I |
| Messages | Read a worker's conversation when direct replies are disabled. | I |

## What exists today

These facts were read in the code at `1d6ac963`.

### The website

- `App` in `src/frontend/src/app.tsx` shows `NotConnected` for the tabs Files, Git, Actions and Design of a real project, for the terminal panel, for the first run, and for the Workflows page on the Go server.
- `RepoView` in `src/frontend/src/screens/repo.tsx` shows `NotConnected` for every tab of a repository except Command center and Board.
- `ServiceSettings` in `src/frontend/src/screens/service.tsx` has eight sections: Appearance, Defaults, Remote access, Stall watch, Workflow, Git messages, Connections and About. On the Go server, only Appearance, Connections and the standing-rules switch of Stall watch read the server.
- The sample mode draws every screen of this part from `src/frontend/src/data.ts`, `files-data.ts`, `actions-data.ts` and the screens' own sample records. The mode of the old engine reached Files, Git, terminals, notifications and mockups through `src/frontend/src/live/`.
- `src/frontend/src/server/sync.ts` already calls `MapService` and `PreviewService`. Only the mock server answers them.
- The workflow editor in `src/frontend/src/screens/workflows.tsx` edits the old engine's model: phases that hold blocks, a role and steps for each block, and moves between blocks.

### The contract and the server

- `map.proto` and `preview.proto` exist in the public interface. No part of the Go server answers them.
- `UpdateProject` changes only the merge target. `ArchiveProject` archives, and nothing restores or deletes.
- `ProjectService.InspectFolder` and `ReadBaseBranch` are folder operations: a stored command that the web call waits for, polling every 250 milliseconds for up to 25 seconds.
- Every message of the link is at most 65,536 bytes.
- The comment of `LinkService` already names "a byte stream" as a later call beside the stream that presents `Lgtm-Link-Token`.
- The Workflow part reads an optional folder of workflow files. `src/server/internal/app/start.go` passes no folder, so every project uses the shipped build loop.
- The stall of a worker is a fixed 10 minutes (`workerStallAfter` in `src/server/internal/agents/sweep.go`), set through `app.Limits.WorkerStall`.
- A machine's agent limit comes from the client's settings file. The server caps it at 64.
- `LGTM_PUBLIC_URL` is an environment setting of the server. The compose stack sets it to the loopback address of the web port.
- The compose stack restarts the server with `restart: unless-stopped`.

### The client

- The client knows its saved folders and the worktrees it made, in `src/client/internal/state/`.
- `MergeBranch` already merges without hooks, and undoes a merge with conflicts.
- No code of the client reads a file for the server, writes a file, runs a shell for a person, or runs a product.

### Facts checked earlier

- `github.com/creack/pty` 1.1.24 ran a shell in a pseudo-terminal on 2026-11-25, on Linux, macOS and the Berkeley Software Distribution (BSD) systems.
- OpenPencil is pinned at commit `cb717376a6252b0387f95d1e8bf33a0b196eb9bf` in `third_party/open-pencil/`, with its licence and its build recipe. Its web editor is a static application.
- Floorplan writes `floorplan/index.html` and `floorplan/graph.json`. The graph holds `meta.generatedAt`, `meta.counts.files`, `meta.counts.loc`, `nodes` and `links`.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-06 | The owner asked for a terminal beside the conversation, and for Git with a changed-file tree and diffs. |
| 2026-11-11 | The owner asked for the Files view. The service lists one folder at a time and returns one file at a time. Every path is checked on the machine. |
| 2026-11-12 | The Files view edits one file at a time, with CodeMirror 6. The base branch is read-only. A save carries the version that the owner opened. |
| 2026-11-13 | The owner asked for notifications through ntfy and email, the remaining Git actions, and a Workflows tab with a visual editor. |
| 2026-11-17 | A terminal reattaches after a reload. |
| 2026-11-23 | Actions are GitHub Actions workflow files, used one to one, and the screen is named Actions. The Design view shows what was drawn, what runs, and the architecture. The owner chose Floorplan for the map. The terminal opens as a panel from the sidebar. Each save of a workflow is a version. |
| 2026-11-25 | A running product is reached at the address of the server and passed through the link to its machine. The foundation design gives each one a port of its own. |
| 2026-11-28 | Nothing has shipped, so a contract may change in place. |
| 2026-11-29 | Security issues do not block the build. A penetration testing sprint is the very last work. |
| 2026-12-01 | The owner ordered stage 2 with this part ninth, and kept 80 of the 82 unassigned lines. A designer's additions are not approved by being in a design. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. This design follows it where it had chosen otherwise: pushes as the bot or the owner, the data folder in About, terminals that show an agent's commands and outlive a restart, the stall watch's values, workflow overrides as files with blocks and roles, fix sprints that merge on their own, actions run as their files say, agents' replies on mockup comments, an approved design that moves the project to Plan, and OpenPencil that edits. The lines of the mock that no design owned are sprint I. |
| 2026-12-02 | The owner decided that notifications use only ntfy for now. Email is not built, and other carriers come later. This replaces the email half of the decision of 2026-11-13 and the mock's email section. |
| 2026-12-02 | The owner decided that Files is a small editor: it creates, renames and deletes files and folders, and a later part may replace its editor with a full one built on Monaco. |
| 2026-12-02 | The owner decided that labels on files, from the idea of 2026-11-29, are part of Files. Sprint J builds them after part 12. |
| 2026-12-02 | The owner decided against WebSocket upgrades through a preview, against pictures of mockups taken on the server, because drawn frames show exactly what runs, and against a screening of pictures for registered secrets (issue 857). |
| 2026-12-24 | Preview frames can now pass WebSocket upgrades for hot reload. The earlier decision on those upgrades is superseded. |
| 2026-12-02 | The owner kept for later more of GitHub's Actions tab than the mock shows, after a comparison of what is missing that does not make the view a copy of GitHub's (issue 1615). The owner also kept for later the secrets of a run other than `GITHUB_TOKEN`, which will be kept in OpenBao when they are built. |

## What the owner observes when this part is done

### Sprint A: Files and Git

- The Files view of a project lists its checkouts: the lead's worktree, each team lead's and worker's worktree, and the main checkout. The owner opens folders one at a time and searches file names.
- A text file opens in the editor, a picture shows as a picture, and any other file shows its size, type and a download.
- The owner edits a text file of a worktree and saves it. A file that an agent changed since it was opened is not overwritten, and the page says so.
- The owner commits the saved file with a message.
- The owner creates a file or a folder, renames or moves one, and deletes one, in a worktree. The agent of the worktree hears of each change.
- The main checkout opens read-only.
- The Git view shows a checkout's branch, machine, agent, and its distance from its parent branch. It lists staged and unstaged changes with line counts, and draws each file's diff in unified or split view.
- The owner stages, unstages, discards and commits. The history lists commits with their authors and branches, and each commit opens its files and diffs.
- The owner updates a worktree from its parent branch and integrates a team's branch into the project's branch. A refusal lists its blockers.
- A merge with conflicts shows each conflicted file as the owner's side, the base, the other side and the result. The owner chooses per conflict, marks the file resolved, and continues or aborts the merge.
- A machine that goes offline leaves the view in place, marked offline.

### Sprint B: settings of the service and of a project

- Settings → Remote access stores a public address. New machine tokens and the links of notifications use it.
- Settings → Connections chooses whether pushes and pull requests appear as the bot or as the owner, as the mock's "Pushes and pull requests appear as" does, and a project can override it.
- Settings → Defaults and a project's settings choose whether merges remove agent credits.
- Settings → Git messages chooses the model, and the Git view's "Generate" writes a commit message from the staged changes.
- Settings → About shows the version, the data folder, the state of the database and the vault, the machines, and the licence. It checks for an update and restarts the server.
- A machine's agent limit changes on its Machines page.
- A project is renamed and its goal changed. The lead hears of a new goal.
- An archived project is restored or deleted. A deleted project leaves every list.
- A project's Workflow settings set agent review, review rounds, the points of the stuck rule and a lead's cap of points, the nightly full run, and whether fix sprints that users cannot see merge on their own, which is on for a new project.

### Sprint C: terminals

- Settings → Remote access turns terminals on.
- The sidebar's Terminal entry and Control with the backtick key open the panel under the view, in the open project or repository, or on a chosen machine.
- The owner opens several terminals in the checkouts of a project, switches, renames and closes them.
- The shell is the machine's real shell, with its prompt, history, completion, full-screen programs and Control and C.
- A reload, a second browser, a restart of the server, a restart of the client and a short network break all return to the same shell. A second page watches read-only until it takes over.
- An agent's shell commands run in sessions of the terminal panel. The owner watches an agent's session read-only, as the mock's "Watch agent session" does, and "Take over agent session" interrupts the command and gives the keyboard to the owner.
- "Paste in terminal" under a shell command in an agent's message puts the command in the project's terminal without running it.

### Sprint D: the stall watch and the workflow editor

- Settings → Stall watch sets when assigned work, a worker and a lead count as stalled, the one wake, replacement, the wait and the tries after a usage limit, restarts after a crash, and the closing of an idle team, with the mock's values as defaults. The server follows the settings.
- Settings → Workflows lists the shipped build loop and every override file, with its scope and the projects that use it, and draws its phases, blocks and moves.
- The owner clones a workflow as the service's override or a repository's, and edits its phases, blocks with their roles and steps, moves with their conditions, and settings. Problems show before a save.
- Each save is a version. The owner discards edits or restores an older version, and deletes an override.
- Settings → Workflow chooses the folder of the owner's overrides and shows that a repository's `.lgtm` folder wins over them, and sets the defaults of test-first work, agent review and review rounds.

### Sprint E: notifications and the first run

- Settings → Notifications sets up ntfy, keeps its token secret, and sends a test. It offers no email, by the owner's decision of 2026-12-02.
- The owner chooses the events, and quiet hours with a bypass for urgent events.
- Each event reaches ntfy when it is on. A failed delivery shows its reason and can be sent again. The history opens the related work and marks notifications read.
- Home invites the owner to set up phone alerts until ntfy is on or the invitation is dismissed.
- A fresh server opens the first run after the sign-in. After the step of part 6, the owner chooses or enters the first repository folder, sees its branch and remote, writes the first goal and chooses the model for Git messages.

### Sprint F: Actions

- The Actions view lists the repository's GitHub Actions workflow files, with their triggers, jobs and steps, and opens each one in Files.
- The owner runs an action. An agent runs one with a tool, and LGTM Studio runs one when its trigger happens, such as after a merge or every night. Its jobs and steps show their progress, and each step's log grows while it runs. The run names who started it.
- A finished run shows its outcome, commit, branch, timing, test counts and the failed tests.
- Past runs filter by action. A failed full run marks the view.
- The project's Workflow settings name the check and the full run among the actions. Status shows the latest of each.
- Git → Review merge shows the latest full run, the latest review and the size of the change for a merge that waits for the owner.

### Sprint G: previews and the architecture map

- A project's Settings → Previews adds, changes and removes previews: a name, a command, a port and a machine.
- The Browser page lists the previews with their state, command, branch, machine, port and error. The owner starts and stops each one.
- A running preview shows in a frame, reloads, and opens in a new tab.
- The Architecture page asks the lead to draw or update the map with Floorplan, shows that it is being built, and then shows the map with its build time and counts.

### Sprint H: mockups and the design file

- A designer or a lead records mockups with a new tool. The Design view shows the screens with their revision, status and unseen changes.
- A screen opens in a frame at phone or desktop size, with its states. A changed screen opens beside its previous revision.
- The owner approves a screen or the whole design, and the approved design moves the project to Plan. The owner comments on a screen or on the whole design, and the designer's reply shows under the comment.
- Components and data fields list with their examples, matches and uses.
- A repository's design shows which projects change each screen. Its design file shows its path, last change, flows, components and values beside the website's.
- "Edit design" and "Open in OpenPencil" open a mockup's design or the repository's design file in OpenPencil, and a save there reaches the checkout.

### Sprint J: labels on files

- The owner labels a file or a folder of a repository in Files as "Personal" or "Scratch", and removes a label. Every checkout of the repository shows the label.
- An agent that reads a file labelled "Personal" gets "No such file or directory". The agent asks for it with a tool, the owner approves or denies the request on the website, and an approved file reaches the agent as a copy. A file that the owner attaches to a message reaches the agent without a request.
- A file labelled "Scratch" never appears among Git's changes. Seven days after its last change it moves to the archive of the repository, and 30 days after its last change it is deleted. Files lists the archived files, and the owner restores one.

## The rules

### The service stream and machine calls

- **`Serve` is a call beside the stream.** The client opens it after every Welcome, with the header `Lgtm-Link-Token`, and sends `ServeOpen` first. The server answers `ServeReady`.
- **A machine has at most one service stream.** A newer one ends the older one with `aborted`. A service stream ends when the stream of its token ends.
- **A machine call is not a command.** The server stores none. The history rule of 2026-11-28 does not touch it. A call that a lost stream cuts off fails on the website with `unavailable` and "The machine is not connected."
- **A read is answered at once or not at all.** A call without a reply after 20 seconds fails with `deadline_exceeded` and "The machine did not answer in time." A call that carries bytes ends when 60 seconds pass without a message of it.
- **A change is done once.** A web call that changes a checkout requires `Lgtm-Request-Key`. The server keeps a receipt under the key, by the rules of `AgentService`, and gives the call the identifier stored with that receipt. The client keeps the reply of each changing call for 10 minutes, and answers a repeated identifier with that reply without running anything.
- **Bytes travel in chunks of at most 32,768 bytes.** Every message of the service stream keeps the link's limit of 65,536 bytes.
- **Each side gives credit.** A sender has at most 8 chunks of one call that the receiver has not credited.
- **A machine has at most 64 open calls.** Another is refused with `resource_exhausted` and "The machine is busy."
- **The client refuses what it does not hold.** A call for an unknown checkout, terminal, run or preview gets the error kind `NOT_FOUND`.
- **A client of an older revision never meets this stream.** Nothing has shipped, so every client of this part speaks it.

### A checkout and its paths

- **The website names a checkout, never a path of one.** `CheckoutRef` names a folder or an agent. The server finds the machine and the path in its records.
- **A project's checkouts** are the worktree of its lead, the worktrees of its team leads and workers that exist, and the main checkout of its repository. A repository's checkouts are its main checkout.
- **The parent of a checkout** is the project's merge target for a lead's worktree, the project lead's branch for a team lead's, and its team lead's or lead's branch for a worker's. The main checkout has the upstream of its branch, or none.
- **The client checks the checkout again.** Its path must be a folder that the client saved or a worktree that it made, after symbolic links are resolved.
- **A path inside a checkout is relative.** It uses `/`, is at most 4,096 bytes, and holds no empty, `.` or `..` element and no zero byte.
- **A path never leaves its checkout.** The client opens each element without following a symbolic link that leads out of the checkout. On Linux it uses `openat2` with `RESOLVE_BENEATH`. A path that leaves gets the error kind `OUTSIDE`.
- **`.git` is never listed, read or written.**
- **The main checkout is read-only here.** A write, a stage, a discard, a commit, an update, an integration or a conflict choice there gets `failed_precondition` and "The main checkout is read-only here." Its folder `.lgtm` is one exception, by the rule "A repository's `.lgtm` folder is writable" of the workflow editor. A save of the design editor is the other, by the rules of "The design file".
- **A checkout whose machine is offline** gets `unavailable` and "The machine is not connected." The website keeps its last listing and marks it offline.

### Files

- **A folder is listed alone.** An entry has its name, its kind, its size and its Git mark. Folders come first, then files, each by name in byte order. A listing holds at most 2,000 entries and says when it was cut.
- **A folder's Git mark** is "modified" when anything inside it changed.
- **A search finds file names.** It matches a path that contains the query, ignoring case, among tracked files and untracked files that Git does not ignore. It returns at most 200 paths.
- **The client finds a file's type from its bytes.** It sniffs the first 512 bytes with the standard library's `net/http.DetectContentType`. Portable Network Graphics (PNG), Joint Photographic Experts Group (JPEG), Graphics Interchange Format (GIF) and WebP pictures are images. A file that is valid Unicode Transformation Format 8 (UTF-8) and sniffed as text, or as nothing more specific, is text. Every other file is binary, and so is a Scalable Vector Graphics (SVG) file that the page would otherwise draw.
- **A text file of at most 1 mebibyte (MiB) opens in the editor.** A larger text file and a binary file show their size, type and a download.
- **A download is read in parts of 1 MiB.** A file of more than 64 MiB is refused with `resource_exhausted` and "The file is larger than 64 MiB."
- **A picture is shown as it is.** No read of Files screens a picture or the text of an SVG file for registered secrets, by the owner's decision of 2026-12-02 on issue 857. A text file passes the client's outgoing filter as today.
- **Only an existing text file is saved.** A save holds UTF-8 text of at most 1 MiB, and the Secure Hash Algorithm 256 (SHA-256) digest of the text that the owner opened.
- **A save of a changed file is refused.** When the file's SHA-256 differs from the one the owner opened, the save gets `aborted` and "The file changed since you opened it." The page reads the file again and shows both versions.
- **A save replaces the file at once.** The client writes a temporary file in the same folder, keeps the file's mode, flushes it to disk and renames it over the file.
- **The agent of a worktree hears of a save.** The server adds a notice to that agent: "The owner changed {path}."
- **"Commit" in Files commits that one file.** It is a Git commit of the path, with the owner's message. After a rename it commits the old and the new path, and after a deletion the deleted path.
- **The editor's unsaved state belongs to the page.** The server knows nothing of it.
- **Files creates, renames and deletes, as a small editor.** This follows the owner's decision of 2026-12-02. The editor stays CodeMirror 6, and a full editor built on Monaco is a later part.
- **A new entry** is an empty file or an empty folder at a path that does not exist. Its parent folder must exist.
- **A rename** moves a file or a folder to a path inside the same checkout that does not exist. It is a rename of the file system, not of Git. A path that would leave the checkout gets the error kind `OUTSIDE`.
- **A deletion** removes a file, or a folder with everything in it. A folder's deletion names the number of entries that the page showed, and the client refuses it with "The folder changed since you opened it." when the number differs. Nothing deleted goes to a bin.
- **The main checkout refuses all three**, as it refuses a save. `.git` is never created, renamed or deleted, and neither is a path inside it.
- **The agent of a worktree hears of each change**, as of a save: "The owner created {path}.", "The owner renamed {old_path} to {path}." or "The owner deleted {path}."

### Git

- **The status of a checkout** holds its branch, its head, how many commits it is ahead of and behind its parent, its staged and unstaged changes, and an open merge with its conflicted paths. It lists at most 2,000 changes.
- **A change** has its path, its old path after a rename, its index and worktree status letters, its added and deleted lines, and whether it is binary.
- **A diff is one file's patch.** It is the staged change, the unstaged change, or the change of a commit against its first parent, with 3 lines of context unless the page asks for 0 to 20. A patch of more than 2 MiB is marked large and holds no lines. A binary change holds none either. The page draws unified and split views from the patch.
- **The history** is the commits of the checkout's head, newest first, 30 at a time. A commit has its hash, its parents, its author's name, its time, its subject and the local branches and tags that point at it. A commit opens with its message of at most 4 kibibytes (KiB) and its changed files with line counts.
- **Stage and unstage** take named paths or all.
- **Discard** restores the worktree's version of named tracked paths, or of all of them, from the index. It never deletes an untracked file.
- **A commit** takes a message of 1 to 4,096 bytes. Without paths it commits the staged changes. With paths, from Files, it commits those paths only. Git runs no hook of the repository.
- **The author of the owner's commit** is the checkout's own Git identity in sprint A, and the identity setting from sprint B on.
- **Update from base** merges the checkout's parent into it. It is refused with "The checkout has uncommitted changes." when it has a change, and with "The agent of this checkout is working." while that agent works.
- **Integrate** merges a team lead's branch into the project lead's worktree, without fast-forward and without hooks.
- **The blockers of an integration** are each true condition of this list: an agent of the team is working; a task of the team's sprints is claimed or in review; the project lead is working; the lead's worktree has a change. The server checks the first three. The client checks the last. `CheckIntegration` returns the blockers. `IntegrateTeam` with a blocker gets `failed_precondition` and "The team cannot be integrated yet."
- **A merge with conflicts stays open** for the conflicts view. A merge that the client made in a checkout is never undone by itself, unlike the merges of part 5.
- **A conflict is shown in parts.** The client merges the three versions of the index with `git merge-file --diff3 -p` and returns lines both sides agree on, and blocks with the owner's lines, the base lines and the other lines. A conflicted file of more than 48 KiB is too large to show, and the page says so.
- **A conflict choice names the version it was made on.** The fingerprint is the SHA-256 of the three versions. A choice on another fingerprint gets `aborted` and "The conflict changed."
- **A choice writes the result and stages the file.** Each block takes the owner's side, the other side, or both. "Mark resolved" stages the file as it is.
- **Continue** commits the merge with Git's message when no conflict is left. **Abort** runs `git merge --abort`.
- **A project's merge** is shown from `Project.merge` of part 5. No machine call is needed.
- **A commit, an update or an integration in an agent's worktree** adds a notice to that agent that names it.

### Settings of the service

- **The server keeps one record of settings** in PostgreSQL, with a revision. A change names the revision it was made on. Another revision gets `aborted` and "The settings changed since you opened them."
- **The public address** is empty or an `https` address of at most 512 bytes with a host and no path. It replaces `LGTM_PUBLIC_URL` in new machine tokens and in the links of notifications. When it is empty, `LGTM_PUBLIC_URL` is used.
- **Port forwarding** is shown when the public address is empty. The page shows the command `ssh -L <port>:127.0.0.1:<port> <host>`, with the port of the address that the page uses and the name of the machine that hosts the server.
- **Pushes and pull requests appear as the bot or as the owner.** The setting is "The bot", the default, or "Me", as the mock's "Pushes and pull requests appear as" in Connections shows. "The bot" is a GitHub App of the owner's LGTM Studio, whose name ends in `[bot]`. The owner creates it once from Connections with GitHub's app manifest flow, and its private key lives in OpenBao. "Me" is the first connected GitHub account of the owner.
- **The chosen account pushes and opens pull requests.** The server hands the chosen account's token to the client for each push and each pull request, by the rules of part 6 for a secret: through a call beside the stream, kept in memory, never in a file or a log. The commits of agents and the owner's commits, updates and integrations carry the account's name and no-reply address as author and committer, through `GIT_AUTHOR_NAME`, `GIT_AUTHOR_EMAIL`, `GIT_COMMITTER_NAME` and `GIT_COMMITTER_EMAIL`. A change applies to the next start. Without a connected account, the checkout's own Git identity and credentials stay.
- **Agent credits are lines of a commit message**: each line that starts with `Co-Authored-By:` and names no person of the repository, and each line that starts with `Generated with`. When removal is on, the client leaves these lines out of every merge message that it writes: `MergeBranch` of part 5, an update and an integration.
- **Removal of credits also reaches the harness.** A start with removal on writes the credit setting of Claude Code into the agent's own harness folder of part 6. Item s2-rest-B-C confirms the setting's name on the pinned release. A harness without such a setting is left as it is.
- **The model for Git messages** is a harness, a model and an optional effort, chosen from the latest descriptions of the machines.
- **"Generate" writes a commit message.** The server sends `GenerateText` to the checkout's machine, with a fixed instruction and the staged patch cut to 48 KiB. The client opens a session of the chosen harness and model in an empty temporary folder, with the most restrictive permission level, sends the text as one prompt, and returns the agent's text. It closes the session after the reply or after 60 seconds.
- **The generated message is one line.** The server keeps the first line, without a trailing full stop, cut to 100 bytes at a whole character. A model or a harness that the machine does not offer gets `failed_precondition` and "The model for Git messages is not available on this machine."
- **The status of the server** holds its version, the contract revision, its start time, whether the database answers, the state of the vault, the machines online and in all, the data folder of the stack, and its licence, the Apache License 2.0, as the mock's About page shows.
- **The data folder** is the folder of the stack's volumes of PostgreSQL and OpenBao on the machine that hosts them, as the stack's setting `LGTM_DATA_FOLDER` names it, shortened under the home folder as the mock shows it.
- **An update check reads `LGTM_RELEASE_URL`.** It is an `https` address of a JavaScript Object Notation (JSON) document with a field `version`. The answer is "up to date", "a newer version", "no release source is set" or "the release source could not be read". The check waits at most 10 seconds.
- **A restart ends the server process.** `RestartServer` answers, ends every watch, and ends the process one second later with exit status 75. The stack's restart policy starts it again. Agents keep running on their machines, by the survival design.

### Settings of a project

- **A project's name** is 1 to 80 characters after trimming. A new name changes no branch.
- **A project's goal** is 1 to 4,096 bytes. A new goal sends the lead a notice: "The owner changed the goal: {goal}"
- **A restored project** is active again. Its agents stay as they are.
- **Only an archived work project can be deleted.** A deleted project leaves every watch through its removed arm, with its agents, threads, sprints, tasks, posts, requests and reviews. Nothing on a machine is removed. A deleted project cannot be restored.
- **A project's workflow settings** are optional values over the effective workflow: agent review, the rounds of a full review, the points of the stuck rule, and a lead's cap of points. When a sprint keeps its copy of the workflow, the project's values replace the workflow's. A change reaches the sprints that are planned after it, by the rule of the loop design.
- **Fix sprints that users cannot see merge on their own,** on by default for a new project, as the mock's project settings show. A fix sprint that the lead moves to Done under `fix_users_cannot_see`, after a passing full run, is merged into the project's branch by the server without the owner. A merge into the repository's base branch always waits for the owner, as the mock's "Fix sprints merge on their own" says.
- **The nightly full run** is on by default for a new project. It runs the project's full run every night when the code of the project's branch changed that day, and the owner gets a one-line summary.
- **A project can override** the account that pushes and the removal of credits, as the mock's "On GitHub, appear as" does.

### The agent limit of a machine

- **The owner sets a limit from 1 to 64,** or clears it.
- **The limit reaches the machine in its state.** `MachineState.agent_limit` carries it with a new revision. The client's runner uses it for new starts. An agent above a lowered limit keeps running.
- **The server uses the same limit** for its own checks of a full machine. `Client.agent_limit` shows the owner's limit when one is set, and the machine's own otherwise.

### Terminals

- **Terminals are off until the owner turns them on** in Settings → Remote access. While they are off, an open is refused with `failed_precondition` and "Terminals are turned off in Settings." Turning them off closes every terminal.
- **A terminal has a place.** It is a project, in one of its checkouts, by default its lead's worktree; a repository, in its main checkout; or a machine, in its workspace folder.
- **Only a signed-in owner opens one.** The terminal runs the shell named by the client's `SHELL`, or `/bin/sh`, as a login shell, in a new session with a pseudo-terminal.
- **The shell's environment** is the client's own, without the variables whose names start with `LGTM_`, with `TERM=xterm-256color` and `COLORTERM=truecolor`.
- **A machine runs at most 8 terminals.** A name is 1 to 64 bytes, and a new one is "Terminal {n}".
- **No byte of a terminal is stored.** The client keeps the last 64 KiB of output in memory. Neither the client nor the server writes input or output to a disk or a log. The server stores only a terminal's name, place, machine and state.
- **A terminal lives while its shell lives.** It ends when the shell exits, when the owner closes it, 5 minutes after the last page left it, as the mock's "Disconnected shells stay available for five minutes" says, or when terminals are turned off.
- **A restart of the client keeps its terminals.** Each shell is held by a keeper process, as an agent is. After its start, the client attaches every keeper again and reports its terminals, as the mock's "This session opens again when the machine connects" says.
- **A break does not end a terminal.** After a new Welcome, the server attaches each open terminal of the machine again. A terminal that the client no longer holds ends.
- **Output has offsets.** Each terminal counts its output bytes from 0. A page attaches with the offset it has. Output from there is sent when it is still kept, and otherwise the oldest kept output, with a mark that some was lost.
- **One page holds the input.** A page that attaches holds the input when no page does. "Take over" moves the input to the asking page. Input from a page that does not hold it gets `failed_precondition` and "Another page holds this terminal."
- **Input travels in short calls.** A call holds at most 4,096 bytes and a sequence number of its page, so the server keeps the order and drops a repeat. The page gathers keys for at most 10 milliseconds.
- **The size of the page that holds the input wins.** A size has 10 to 500 columns and 5 to 300 rows.
- **The page renders with xterm.js.** Text size, copying, clearing the scrollback and the extra keys of a phone belong to the page.
- **"Paste in terminal"** opens the terminal of the message's project, or a new one, and writes the command without a line break.
- **An agent's shell commands run in terminals.** The runner declares the client capability `terminal` of the Agent Client Protocol, so that the pinned adapters run an agent's commands with `terminal/create` in terminals that the client holds. Each is a session of the agent's project, named after the agent, in its worktree. The owner watches it read-only, and the owner's keys are not sent, as the mock's "You are watching, and your keys are not sent" says.
- **"Take over agent session"** interrupts the agent's running command, ends its tool call as interrupted, and moves the input to the owner. The session then belongs to the owner. Item s2-rest-C-C first confirms `terminal/create` on both pinned adapters and records it in a fixture. A harness that does not use it runs its commands as today, and they show in its thread only.

### The stall watch

- **Stall watch is on by default.** Off, the server sends no stall notice, no nudge and no replacement.
- **A worker stalls** when it is working and has stored no output for the worker time, 10 minutes by default. Its lead hears it once in each turn, as today.
- **A lead stalls** when a project lead or team lead is working and has stored no output for the lead time, 20 minutes by default. A team lead's project lead hears it. A project lead's stall becomes an entry of the bell.
- **Assigned work stalls** when a task has been assigned or claimed for the assigned time, 5 minutes by default, and its holder has not started on it. The holder's lead hears it once for each assignment.
- **One wake comes first,** on by default, as the mock's "Wake it once first" says. A stalled agent receives one message from LGTM Studio: "You have written nothing for {time}. Say what you are doing." Ten minutes later, when it is still stalled, its lead is told. A stalled team lead goes to the project lead, and a stalled project lead comes to the owner.
- **A replacement** comes after 3 stalls in a row by default, from 1 to 9. The N-th stall in a row of one worker on the same work stops the worker, returns its task to the queue, and tells the lead.
- **A wait after a usage limit** is 5 minutes by default, and the tries are 12 by default, as the mock's "Wait after a usage limit" and "Try again" show. An agent that a usage limit stopped is tried again after each wait, up to the number of tries. Then the agent stops, and the failure comes to the owner.
- **Restarts after a crash** are 1 by default, from 0 to 9. An agent that failed because its harness process died is resumed by the server, at most that many times in one hour. A resume that fails ends the retries.
- **An idle team is closed** after 60 minutes by default, from 5 to 1,440. A team whose lead and workers have all been idle for that time, and whose sprints have no queued or claimed task, has its agents stopped, and its branch stays. The project lead hears it.

### The workflow editor

- **The editor edits phases, blocks and moves, as the mock's editor does.** A phase holds blocks. A block has a name, a role and its steps. A move goes from a block to a block, with its condition and its gate. The workflow's settings are edited beside them. The `Workflow` message of the loop design gains the blocks of each phase, each with a role and steps, and the Workflow part runs a phase by its blocks: a block's role is the role of the agent that does it, and its steps are the instructions that agent receives.
- **A phase without blocks is one block.** That block has the phase's identifier, name and steps, and the phase's lead does it: the project lead for a phase of the project, and the team lead for a phase of a sprint. So a workflow file without blocks keeps working, and the shipped build loop has no blocks. The orchestrator decided this on 2026-12-02.
- **The rules of a block.** A phase has at most 32 blocks. A block's identifier has the form of a phase's identifier, and it is unique among the blocks of the workflow. A block has a name and a role. The role is that of a lead or a worker: project lead, team lead, builder, test writer or reviewer. The steps of a phase and of its blocks hold at most 24 KiB together. A move may name a block of the phase that it leaves and a block of the phase that it enters. A move still joins two different phases, and the Board moves a sprint by its phases.
- **The lead receives the blocks.** When a project or a sprint enters a phase with blocks, the lead's message of the phase holds the phase's steps, then each block in its order, with its name, the agent of its role, and its steps. A move out of the phase names its blocks.
- **A repository's `.lgtm` folder is writable.** In a main checkout, the client takes `CreateEntry`, `WriteFile` and `DeleteEntry` for the folder `.lgtm` and the entries under it, and refuses them with `READ_ONLY` everywhere else. A path that reaches through a symbolic link, at `.lgtm` or under it, is refused with `READ_ONLY` too. Every other change of a main checkout stays refused, a rename of `.lgtm` included. The facts of a file under `.lgtm` say that it is writable. The orchestrator decided this on 2026-12-02.
- **The stack's folder of workflow files is writable.** `deploy/compose.yaml` binds the folder of `LGTM_WORKFLOWS_FOLDER` read-write, so that a save of the service's override can reach it. The orchestrator decided this on 2026-12-02.
- **Overrides are files, as the mock shows.** The owner's overrides are the workflow files of a folder that the owner chooses in Settings → Workflow, `~/.lgtm` by default, on the machine that hosts the server. A repository's overrides are the files of its `.lgtm` folder in the main checkout, and they win over the owner's. The order is repository, owner, shipped, as in the loop design. The server reads and writes these files through that machine's client with the service stream, and "Check again" reads the folder again.
- **Settings → Workflow chooses the folder and shows the order** and which override applies to each repository. It sets the defaults of test-first work, agent review and review rounds, which are the settings of the service's override. A change there clones the shipped workflow as the service's override when none exists.
- **A clone** copies a workflow into the service's scope or into a repository's scope that has no override.
- **The server checks a workflow before it saves it**, with the checks of the Workflow part. `ValidateWorkflow` returns every problem with its place. A save with a problem gets `invalid_argument` and "The workflow is not valid."
- **Each save is a version.** A save names the version it edited. A newer version gets `aborted` and "The workflow changed since you opened it." The last 20 versions of each override are kept as whole copies in a folder `versions` beside its file, by the decision of 2026-11-23.
- **Restoring a version is an ordinary save** of that version's copy.
- **Discarding edits belongs to the page.**
- **Deleting an override** removes its file and its versions. Its projects use the next workflow in the order.
- **A sprint keeps its copy.** A save or a deletion reaches only the sprints planned after it.

### Notifications

- **One carrier exists: ntfy.** It has an on switch. Its token is kept in OpenBao, and the page learns only whether it is set. Email is not built, by the owner's decision of 2026-12-02, and the website shows no email section on the Go server. Other carriers are later.
- **ntfy** takes an `https` server address of at most 512 bytes, a topic of 1 to 64 letters, digits, `_` or `-`, and an optional token.
- **The events** are a question, an approval, a merge that waits, an agent that failed, a sprint that is done, an account near its limit, and a post that waits for the owner's reply. Sprints and posts are off by default, and the others are on.
- **The notifier follows the change feed.** Each source record makes at most one notification, by its event and its identifier. A notification has a title and the website route of its work.
- **A notification goes to ntfy when it is on,** within 10 seconds. ntfy receives a `POST` with the title, the text and the full link. Each attempt waits at most 15 seconds.
- **A failed delivery is tried once more after 1 minute.** It then stays failed with its reason, until the owner sends it again.
- **Quiet hours** have a start, an end and a time zone of the Internet Assigned Numbers Authority (IANA) database. A notification made in quiet hours is held. When they end, each held notification whose work is still open is sent, oldest first, as the mock's "Open alerts are sent when quiet hours end" says. With the bypass on, an agent that failed and an account near its limit are sent at once.
- **A test** sends a fixed message through ntfy and returns whether it was accepted, with the server's reason.
- **The history** holds the newest 200 notifications of the last 30 days. Each one opens its work, and the owner marks one or all read.
- **The invitation to phone alerts** shows on Home until ntfy is on or the owner dismisses it.
- **The bell does not change.** Notifications are the copies that leave the server.

### The first run

- **The first run opens on a server with no repository** whose first run is not done. Part 6 gives it the step Harnesses.
- **The step Repository** chooses an online machine and a folder, by entry or from the folders the machine found. It shows the folder's branch and remote through `InspectFolder`, and adds it through `AddRepository`.
- **The step First project** takes the goal and the model for Git messages. It stores the model and creates the project with `CreateProject`, with the defaults of New project.
- **Finishing or skipping** marks the first run done. Finishing opens the new project.

### Actions

- **An action is a GitHub Actions workflow file** in `.github/workflows/`, ending in `.yml` or `.yaml`, read from the checkout's working tree.
- **The client reads each file** with `gopkg.in/yaml.v3` 3.0.1 and returns its name, its trigger lines, its jobs with their steps, and every key that this part does not run.
- **An action runs as its file says,** as the decision of 2026-11-23 and the mock's actions say. The client runs it with a pinned runner of GitHub Actions files on the host, without containers: `nektos/act` at a pinned release, with the label `self-hosted` mapped to the host, in the run's temporary worktree. Expressions, a matrix, `needs`, `uses` steps of published actions, `env`, time limits and `continue-on-error` follow GitHub's rules as that runner implements them. Item s2-rest-F-C first confirms these on the pinned release in a fixture. A job that needs a container or services is refused at its start, with a reason that names the key.
- **Secrets hold only `GITHUB_TOKEN`,** which is the token of the account that pushes (sprint B). Any other secret of a run is empty. Further secrets are later, and the owner decided on 2026-12-02 that they will be kept in OpenBao.
- **Triggers are followed.** LGTM Studio starts a run when an action's trigger happens: `push` when a branch that the trigger names gets a commit through LGTM Studio, such as a merge; `pull_request` before a merge into a branch that the trigger names; and `schedule` at its times, by the server's clock. `workflow_dispatch` and the owner's "Run action" start one by hand.
- **Studio events run locally.** The decision of 2026-12-22 adds [reviewed mappings](2026-12-20-import-wizard/plan.md#how-an-import-keeps-studio-triggers) in all four deployment modes. The server records the event and the approvals it held in one transaction. A repeated delivery cannot queue the same event again. Before creating a run, the server checks the approved main branch and finds a checkout with the event commit. It tries the project’s machine first. Withdrawal discards pending deliveries.
- **Waiting Studio events expire.** The decision of 2026-12-24 sets the same 24-hour limit in all four deployment modes. The clock starts at the event and continues while a run is queued. Each repository keeps at most 64 waiting deliveries, including queued runs. The oldest deliveries expire first. The Actions page shows each expiry as “Not run” with its reason.
- **Ordinary runs continue while Studio checks the source.** A separate worker waits longer between unsuccessful attempts to find a commit. Checking an offline machine does not increase the delay. When a machine reconnects, the server clears the delay for deliveries that could use its folders or lead worktrees. An unreadable main branch leaves the approval in place. The server checks the approval again before dispatch.
- **An ordinary restart keeps waiting deliveries.** On Unix, the server identifies the SQLite file by its inode number. A restart can change the device number. The first start after the update replaces the old identifier without cancelling work. A file system that changes the inode number can still make a restart look like a restore. On Windows, the server uses the file creation time. With PostgreSQL, recreating the database or its migration table triggers restore handling. This includes an upgrade by dump and restore.
- **A detected restore stops recovered work.** In all four deployment modes, the Actions page marks pending deliveries as “Not run” and gives the reason. The server cancels recovered open runs. It sends a cancellation to the runner for each run it had already sent. The runner finishes stopping that run before starting the next one.
- **An in-place rollback can go undetected.** A reconnecting runner reveals a rollback when its acknowledged event number exceeds the server’s record. If the database identity stays the same and no runner reports a higher number, the server cannot distinguish a rollback from a restart. A restored Studio event can then run again within its 24-hour limit. An ordinary queued run has no age limit.
- **The event determines the commit.** A task starts a run when its work is accepted. A reviewer’s task never counts as completed work. The accepted result supplies the commit. A task without a commit uses the current project branch. A closed review round uses the commit named by the review or the current main branch when the review names none. A merge uses the merged commit.
- **The runner supplies the event in its private workflow copy.** The runner verifies the approved workflow bytes at the run commit. The event name is `repository_dispatch`. The value of `github.event.action` is the selected Studio event. A declaration in the workflow file grants no permission to run it. Job conditions still apply. A reached step that directly requires absent pull request data reports a missing input. An expression with a fallback keeps its normal behavior. Studio uses the same network, tool, cache and sandbox rules as other local runs. Studio sends no dispatch request to GitHub. The job receives no GitHub push credential.
- **An agent runs an action with the tool `run_action`,** as the mock's runs started by agents show. The tool names an action file and a commit of the agent's worktree, and returns when the run started. The agent hears the outcome as a notice when the run ends.
- **A run names who started it:** the owner, an agent, or LGTM Studio for a trigger.
- **A run works on a commit.** It is the head of the project lead's worktree for a project, and the head of the main checkout for a repository. The client makes a temporary worktree of that commit under `actions/<run>` in its workspace, and removes it after the run. Uncommitted changes are not in the run.
- **The run's environment** is the agents' environment of the client, with `CI=true`, `GITHUB_WORKSPACE`, `GITHUB_SHA`, `GITHUB_REF_NAME`, `LGTM_RUN_ID` and `LGTM_TEST_REPORTS`.
- **Test counts come from JUnit reports.** After each job, the client reads the Extensible Markup Language (XML) files under `LGTM_TEST_REPORTS`, at most 20 MiB of them, and counts passed, failed and skipped test cases. It keeps at most 50 failures, each with a name and a file of at most 512 bytes and a message of at most 1 KiB.
- **A job's time limit** is its `timeout-minutes`, 60 minutes by default and 360 at most. A step over its limit is stopped, with its whole process group.
- **A machine runs one action at a time.** The server holds the next run as queued until the machine's run ends.
- **A run is a command.** `RunAction` is done when the run started. Its reports carry the jobs, each step's state and the outcome. A run that the machine never took becomes "errored", with the reason of the command's outcome.
- **Logs stay on the machine.** The client keeps each step's output in its state folder for 7 days. The page reads a log in parts with `ReadActionLog`, also while the step runs. The server stores no log.
- **The server keeps the newest 200 runs** of each project and each repository.
- **A project names its check and its full run** among the action files, in Settings → Workflow → Tests. A run of one of them carries that role.
- **The failed-full-run mark** shows when the newest finished run of the full run on the project's branch failed.
- **Status shows the current checks:** the newest run of the check and of the full run on the project's branch.
- **The evidence of a merge** that waits for the owner is the newest full run on the branch's head, or the newest full run of the branch, the newest product review's verdict and grade, and the change's files, added lines and deleted lines against the merge target.

### Frames and the display ports

- **A frame is served on a display port of its own.** The server listens on a range of ports set by `LGTM_DISPLAY_PORTS`, 8790 to 8809 by default, and gives each open frame one free port. At most 20 frames are open at once.
- **A frame's address** is `<scheme>://<display host>:<port>/?lgtm_frame=<key>`. The display host is the host of the public address, or `127.0.0.1` without one. The key is 32 random bytes in base 32.
- **The key is the frame's only pass.** The first request that carries the key sets a cookie of that port, and later requests must carry the cookie. Any other request gets 404.
- **A frame never carries the owner's session.** The display listener removes the website's session cookie from every request, and refuses a response that sets a cookie of that name.
- **A map frame and a mockup frame** end 10 minutes after they open. A page that is open keeps working. They are sandboxed with `allow-scripts allow-popups`, and their Content Security Policy blocks background requests, peer connections and form submissions.
- **A preview frame** ends when the preview stops or the page releases it. The visible Previews screen renews its frame every two minutes through `OpenPreview` with the frame identifier. A frame expires after ten minutes without a request or renewal, also with an open socket. It is sandboxed with `allow-scripts allow-popups allow-forms allow-same-origin`, because its port is its own origin.
- **A preview in a tab of its own** shows the bare page of the site, without Studio and without a sandbox. It has its own frame and display port.
  - The window of Studio that opened the tab renews the frame while the tab exists, also while that window is hidden. An open socket of the site keeps the frame as well.
  - After the tab is closed, the renewal ends, and the port is free for the next viewer that needs it. The frame ends at the latest ten minutes after its last request or renewal. A page that isolates itself, such as some sign-in pages, looks closed to Studio, so the page can still come back in this time.
  - When the window of Studio is closed or loaded again, nothing renews a page without a socket. That page ends ten minutes after its last request.
  - The desktop opens the page in the owner's browser and cannot see that tab. It renews one tab for each preview until the owner opens that preview in a tab again, stops it, or closes the window of Studio.

### Previews

- **The server stores the previews of a project.** Each name is unique in that project and takes 1 to 64 bytes. A port ranges from 1 to 65,535.
- **Preview is an independent role in all four deployment modes.** As of 2026-12-24, the runner can share an existing website without agent permissions, credentials or a harness. The runner account registers one Linux listening socket for the preview. The site can listen on loopback or all interfaces using Internet Protocol version 4 or 6. The runner always connects over loopback. A new listener on that port needs a new registration.
- **A managed launch also requires Agents.** The runner starts a command of 1 to 1,024 bytes in a checked worktree or repository checkout. It supplies the port and a base environment without the agent settings.
- **Stop ends the share.** The runner ends a managed process group. An independently started site keeps running. Removing Preview ends the machine's shares and closes its frames.
- **The server relays Hypertext Transfer Protocol (HTTP) requests.** A request body holds at most 8 mebibytes. A response holds at most 64 mebibytes. The runner resolves the preview identifier to the local endpoint. The server strips Studio cookies.
- **Hot reload uses the frame's WebSocket connection.** The upgrade requires the frame cookie and its exact origin. The same byte limits apply in each direction over the socket's lifetime. The relay limits queued chunks with credits. Release, expiry and loss of authority close the connection.
- **Socket limits leave room for other calls.** Each frame can hold four sockets. A machine can hold sixteen across all frames. Only the new upgrade gets a refusal when either limit is reached.
- **A viewer’s session bounds the lifetime of its frames.** As of 2026-12-24, signing out or reaching the session expiry closes the pages and sockets of that session in every deployment mode. Changing the password closes the frames of every invalidated session.

### The architecture map

- **The map is Floorplan's page** in `floorplan/index.html` of the checkout of the project's lead, or of the main checkout.
- **"Draw" and "Update"** send the lead or the repository agent a message from LGTM Studio: "Build the codebase map with Floorplan in your checkout, or bring it up to date." The map is "being built" from then until that turn ends.
- **The server reads the map's state** with `StatMap` when a page watches it, every 30 seconds while a page watches it, and when the turn ends. The facts come from `floorplan/graph.json`, when it is at most 32 MiB.
- **The page of the map** is served from the checkout, at most 16 MiB, and only `floorplan/index.html` is served. A symbolic link, or a file that is not a regular file, is refused.
- **Whether Floorplan is available to the agent** belongs to part 10, guardrail files and harness settings.

### Mockups

- **A designer or a lead records mockups** with the tool `record_mocks`. It names a commit, the screens, the components, the data fields and a note.
- **A screen** has an identifier, a name, a kind (phone or desktop), the path of its HyperText Markup Language (HTML) file, a note, and its states, each with a name and a path.
- **A component** has an identifier, a name, whether it is real or a draft, the path of an example page, the path of its source, and a note.
- **A data field** has an entity, a name, a sample value, whether it matches the schema, differs from it, is new or cannot be checked, a note, and the screens that use it.
- **The server checks every path at the commit.** It asks the machine for the Git object of each path. A missing path refuses the tool call with "A path of the mockups is not in the commit."
- **Each record is a revision.** A screen keeps its identifier across revisions. A screen whose file's object changed gets the status "changed", a new revision number, and a change that is not seen.
- **A mockup frame** serves the files of the revision's commit, from the folder of the screen's file and below.
- **Thumbnails are frames drawn small.** A frame is live only when it is clicked, as today. The server takes no pictures of mockups, by the owner's decision of 2026-12-02, because a drawn frame shows exactly what runs.
- **Compare** opens the screen's previous revision beside the new one.
- **An approval names the revision that the owner saw.** When a newer revision was recorded since, the approval gets `aborted` and "The mockups changed since the page showed them."
- **The owner approves a screen,** which makes it approved until it changes again. **The owner approves the whole design,** which approves every screen, moves the project to Plan by the owner's move of the build loop, and sends the project lead a notice: "The owner approved the design." This follows the mock's "Design approved. The project moved to Plan."
- **Feedback** is a text of at most 4 KiB on a screen or on the whole design. It is kept as a comment and sent as the owner's message to the designer of the screen, or to the project lead for the whole design: "Feedback on {screen} (comment {id}): {text}". The screen of a comment on the whole design is "the design". The identifier lets the agent answer under the comment with `reply_on_mockup`. This was decided on 2026-12-02, after item s2-rest-H-2 found that the agent could not learn the identifier.
- **An agent's reply is a comment.** The tool `reply_on_mockup` lets the designer or the lead answer under a comment, and the reply shows under it, as the mock's comments do. A reply may name the revision that made the change, and Compare opens it.
- **A reply joins the thread of the owner's comment.** A reply under a reply answers the first comment of its thread. A project lead or a team lead may reply, as either may record mockups. A comment that the caller's project does not hold refuses the call with `UNKNOWN_MOCK_COMMENT`.
- **The repository's main design** is the newest revision recorded in the main checkout. Each of its screens lists the projects whose newest revision has a screen of the same identifier that is not approved.

### The design file

- **A repository's design file** is described by the tool `record_design` of the repository agent: the path of the OpenPencil file, the commit, the flows with their screens, states and pages, the components with their groups, variants and example pages, and the design values beside the website's values in six groups: palette, type, space, shape, motion and icons.
- **"Create the design file"** sends the repository agent a message from LGTM Studio: "Create the repository's design file with OpenPencil, commit it, and record it with record_design."
- **The path and the last change** come from `StatFile` on the main checkout.
- **A mockup's design file** is the `design_file` that `record_mocks` names. "Edit design" on a project opens the file of its newest mockups.
- **A save of the editor is any bytes of at most 64 MiB.** OpenPencil's file is binary. The client accepts such a save in the main checkout, because a repository's design file lives there, and it still requires the content that the editor read.
- **OpenPencil edits, as the mock's "Edit design" says.** The stack runs OpenPencil's pinned web editor as a service of its own. A design frame passes the editor's files to that service and `/files/<name>` to a read of the design file at its commit. A save writes the file into the worktree of the agent that recorded the revision, or into the repository agent's checkout for the design file, through the service stream. That agent hears of it, commits it, and records a new revision.

### Lines of the mock that no design owned (sprint I)

These rules come from screens of the mock that no stage 2 design named. The owner decided on 2026-12-02 that the mock's screens are decided.

- **Settings → Defaults** sets the workspace folder of new repositories ("Where is your workspace?"), the permission level of new agents, and "Need-to-know messages" for new teams, as `ServiceSettings` of the mock does. The server keeps them in the settings record of sprint B.
- **A team's need-to-know** is a switch of each team in Project Settings ("Need-to-know for {team_name}"), set from the default when the team is made. With it on, the team's direct messages are readable only by the agents in them, and a worker posts only to its lead or a paired worker, as the mock's Messages page says. The owner always reads every channel and every agent's conversation. This settles issue 884 and the lines "Team-specific need-to-know visibility" and "Read a worker's conversation when direct replies are disabled".
- **"Runs on" names a project's machine for new agents.** New agents of the project start there, and running agents stay where they are, as the mock's Project Settings say.
- **"Lead may plan" and "Lead may start work" are grants of a project.** A lead without the grant asks the owner before it creates sprints and teams, or before it starts workers. The owner's grant is recorded and shows as "Granted". The agreement of the end result still gates planning.
- **A request carries a recommendation, its evidence, its source and the work it blocks.** The tools by which an agent asks a question or a decision take an optional recommendation, a rationale, references, and the task or statement that the request is about. The request card shows them, and "Accept" answers with the recommendation, as `BriefCard` in `src/frontend/src/ui.tsx` does.
- **A request is attached to its task, and so to the task's sprint.** The card and the sprint's page show it.
- **A question may name a statement of the end result.** The repository's command center and the end result show the questions about each statement, as the mock's "{count} questions about the end result" does.

### Labels on files (sprint J)

These rules build the owner's idea of 2026-11-29 in `docs/features.md`, "Labels on files", which the owner made part of Files on 2026-12-02.
They need the sandbox of part 12, so sprint J comes after part 12.

- **Two labels exist: "Personal" and "Scratch".** The owner defines no other label in this part.
- **A label belongs to a path of a repository.** The server keeps it per repository, with the path relative to the repository's root, so that every checkout and every machine shows the same label. A label on a folder covers everything below it. A path holds at most one label.
- **The owner sets and removes labels in Files,** on a file or a folder of any checkout of the repository. An agent's tool never sets one.
- **The client receives the labels of a repository** in the command `FileLabels`, with a revision, after each change and after each Welcome. It keeps the newest revision in its state folder.
- **"Personal" hides a path from agents.** The sandbox of part 12 hides each path labelled "Personal" in the agent's folder: on Linux the client mounts an empty, unreadable entry over it, and on macOS the profile denies its reading. A read by the agent, through its harness or a shell command, gets "No such file or directory". A new label reaches a running agent at its next start, because a sandbox keeps the view it was started with (part 12, rule 40).
- **An agent asks for a personal file with the tool `request_personal_file`.** It names the path. The request is a permission request of stage 1, part 2, of the action "Personal file", shown with the path on the website. "Allow once" makes the client copy the file into the agent's attachment folder of part 8, and the tool returns the copy's path. "Deny" returns a refusal. No standing rule answers this action.
- **A file that the owner attaches to a message reaches the agent** by the rules of part 8, also when it is labelled "Personal". This is the owner naming it in a message.
- **A label does not reach Git's history.** A personal file that is already committed stays readable through Git, and a copy that an agent made before the label stays where it is. Files marks a labelled path that Git tracks.
- **"Scratch" keeps a path out of Git.** The client writes each path labelled "Scratch" into `info/exclude` of the repository's common Git folder, outside any sandbox, so that every worktree ignores it. A path that Git already tracks cannot be labelled "Scratch", and Files refuses it with "The file is in Git."
- **A scratch file is archived and then deleted.** The client checks once an hour. A scratch file whose last change is 7 days old moves to `scratch-archive/<repository id>/` in the client's state folder, under its path. An archived file whose last change is 30 days old is deleted. The numbers are the owner's first proposal of 2026-11-29.
- **Files lists the archived files** of a repository on each machine, and "Restore" moves one back to its path when that path is free.

## The sprints

Each sprint ends with something the owner can observe.
The order follows what the owner needs every day while building LGTM Studio inside LGTM Studio: the code first, then the settings it depends on, then the terminals.

| Sprint | What the owner can observe at its end | Lines |
|---|---|---:|
| A. Files and Git | The owner reads, edits, creates, renames, deletes, commits and merges in any checkout from the website. | 18 |
| B. Settings of the service and of a project | Every setting of the service and of a project that this part names reads and writes the server, and a commit message can be generated. | 12 |
| C. Terminals | The owner works in a real shell from the website. | 10 |
| D. The stall watch and the workflow editor | The server follows the stall settings, and the owner edits a workflow with versions. | 12 |
| E. Notifications and the first run | Events reach the owner's phone through ntfy, and a fresh server walks the owner to the first project. | 8 |
| F. Actions | The owner runs the repository's GitHub Actions files on a machine and reads their results. | 7 |
| G. Previews and the architecture map | The running product and the map of the code show in the Design view. | 8 |
| H. Mockups and the design file | The drawn screens and the repository's design file show in the Design view. | 12 |
| I. Lines of the mock that no design owned | Defaults, need-to-know, a project's machine, the lead's grants, and requests with recommendations work on a server. | 9 |
| J. Labels on files | Personal files stay hidden from agents until the owner allows a read, and scratch files stay out of Git and age out. | 0 |

Sprint A must come first, because every later sprint uses its service stream.
Sprint J comes after part 12, because the label "Personal" needs the sandbox.
Sprint B must come before C, because the terminals' switch is a setting.
The other sprints may be built in any order after them.

## Contract changes

Nothing has shipped, so link revision 4 and the public interface are amended in place, by the decision of 2026-11-28.
New files and new messages have the numbers given here.
A field added to an existing message, an arm added to an existing oneof and a value added to an existing enum take the next free number when the item is built. The number in brackets counts from today's next free number, in the order of this design's sprints. Parts 6 and 8 claim some of the same numbers, so a builder takes whatever number is free when the item lands.
Every new public service requires a website session. Each call that changes something requires `Lgtm-Request-Key`, under the rules of `AgentService`, unless its row says otherwise.
`GetServer` lists each new service when the server has it, and the website shows a view only when its service is listed.

### Sprint A

#### Link revision 4

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/link.proto`, `LinkService` | Add `rpc Serve(stream ServeUp) returns (stream ServeDown)`, a call beside the stream under the rules of `GetStartInstructions`. |
| `lgtm/link/v1/serve.proto`, new, `ServeUp` | `oneof up { ServeOpen open = 1; CallReply reply = 2; CallBytes bytes = 3; CallEnd end = 4; CallCredit credit = 5; }`. `ServeOpen` is empty. |
| `ServeDown` | `oneof down { ServeReady ready = 1; MachineCall call = 2; CallBytes bytes = 3; CallEnd end = 4; CallCredit credit = 5; }`. `ServeReady` is empty. |
| `MachineCall` | `string call_id = 1`, a lowercase universally unique identifier (UUID); `bool changes = 2`; `string checkout_path = 3`, absolute, at most 8,192 bytes, empty for a call without a checkout; `oneof kind { ListFolder list_folder = 10; SearchFiles search_files = 11; ReadFile read_file = 12; WriteFile write_file = 13; GitStatus git_status = 14; GitDiff git_diff = 15; GitLog git_log = 16; GitShowCommit git_show_commit = 17; GitStage git_stage = 18; GitDiscard git_discard = 19; GitCommit git_commit = 20; GitMergeRef git_merge_ref = 21; GitConflict git_conflict = 22; GitResolve git_resolve = 23; GitFinishMerge git_finish_merge = 24; }`. Later sprints add the arms 25 to 36 below. |
| `CallReply` | `string call_id = 1`; `oneof result { CallError error = 2; ListFolderReply list_folder = 10; SearchFilesReply search_files = 11; FileInfo read_file = 12; WriteFileReply write_file = 13; GitStatusReply git_status = 14; GitDiffReply git_diff = 15; GitLogReply git_log = 16; GitShowCommitReply git_show_commit = 17; GitDone git_stage = 18; GitDone git_discard = 19; GitCommitReply git_commit = 20; GitMergeReply git_merge_ref = 21; GitConflictReply git_conflict = 22; GitDone git_resolve = 23; GitCommitReply git_finish_merge = 24; }`. A reply arm has the number of its call's arm. |
| `CallError` | `CallErrorKind kind = 1`; `string detail = 2`, a fixed sentence of at most 256 bytes. `CallErrorKind`: `CALL_ERROR_KIND_UNSPECIFIED = 0`, `NOT_FOUND = 1`, `OUTSIDE = 2`, `READ_ONLY = 3`, `CHANGED = 4`, `TOO_LARGE = 5`, `DIRTY = 6`, `NO_MERGE = 7`, `GIT_FAILED = 8`, `UNSUPPORTED = 9`, `BUSY = 10`, `OTHER = 11`, each with the prefix `CALL_ERROR_KIND_`. |
| `CallBytes` | `string call_id = 1`; `uint64 offset = 2`; `bytes data = 3`, 1 to 32,768 bytes. |
| `CallEnd` | `string call_id = 1`; `CallError error = 2`, absent for a clean end; `optional int32 exit_code = 3`. |
| `CallCredit` | `string call_id = 1`; `uint32 chunks = 2`, 1 to 8. |
| `ListFolder`, `ListFolderReply` | `string path = 1`, empty for the root. The reply: `repeated FolderEntry entries = 1`, at most 2,000; `bool truncated = 2`. |
| `FolderEntry` | `string name = 1`, at most 255 bytes; `EntryKind kind = 2`; `uint64 size = 3`; `GitMark mark = 4`. `EntryKind`: `UNSPECIFIED = 0`, `FILE = 1`, `FOLDER = 2`, `LINK = 3`, `OTHER = 4`, prefixed `ENTRY_KIND_`. `GitMark`: `UNSPECIFIED = 0`, `CLEAN = 1`, `MODIFIED = 2`, `ADDED = 3`, `DELETED = 4`, `RENAMED = 5`, `UNTRACKED = 6`, `IGNORED = 7`, `CONFLICTED = 8`, prefixed `GIT_MARK_`. |
| `SearchFiles`, `SearchFilesReply` | `string query = 1`, 1 to 256 bytes; `uint32 limit = 2`, 1 to 200. The reply: `repeated string paths = 1`; `bool truncated = 2`. |
| `ReadFile` | `string path = 1`; `uint64 offset = 2`; `uint64 length = 3`, at most 1,048,576; `optional string commit = 4`, a full hexadecimal object name, to read the file at a commit. The reply `FileInfo` comes first, then the bytes as `CallBytes`, then `CallEnd`. |
| `FileInfo` | `uint64 size = 1`; `string media_type = 2`, the sniffed type; `FileKind kind = 3`; `bytes sha256 = 4`, of the whole file; `bool read_only = 5`; `google.protobuf.Timestamp modified_at = 6`. `FileKind`: `UNSPECIFIED = 0`, `TEXT = 1`, `IMAGE = 2`, `BINARY = 3`, prefixed `FILE_KIND_`. |
| `WriteFile`, `WriteFileReply` | `string path = 1`; `bytes base_sha256 = 2`; `uint64 size = 3`, at most 1,048,576. The server sends the text as `CallBytes` and a `CallEnd`, and the client replies after the last byte. The reply: `bytes sha256 = 1`. |
| `GitStatus`, `GitStatusReply` | `optional string parent_ref = 1`. The reply: `optional string branch = 1`; `string head = 2`; `optional uint32 ahead = 3`; `optional uint32 behind = 4`; `repeated GitChange changes = 5`, at most 2,000 and cut to fit the message; `bool truncated = 6`; `optional GitMergeState merge = 7`. |
| `GitChange` | `string path = 1`; `optional string old_path = 2`; `string index = 3` and `string worktree = 4`, one status letter each, or a space; `optional uint32 added = 5`; `optional uint32 deleted = 6`; `bool binary = 7`. |
| `GitMergeState` | `string from_ref = 1`; `repeated string conflicted = 2`, at most 500. |
| `GitDiff`, `GitDiffReply` | `string path = 1`; `DiffSide side = 2`; `optional string commit = 3`; `uint32 context = 4`, 0 to 20. `DiffSide`: `UNSPECIFIED = 0`, `STAGED = 1`, `UNSTAGED = 2`, `COMMIT = 3`, prefixed `DIFF_SIDE_`. The reply: `uint64 size = 1`; `bool binary = 2`; `bool large = 3`; then the patch as `CallBytes`, at most 2 MiB, and `CallEnd`. |
| `GitLog`, `GitLogReply` | `optional string after = 1`, a commit; `uint32 limit = 2`, 1 to 30. The reply: `repeated GitCommitInfo commits = 1`, cut to fit the message; `bool more = 2`. |
| `GitCommitInfo` | `string hash = 1`; `repeated string parents = 2`; `string author_name = 3`, at most 256 bytes; `google.protobuf.Timestamp author_time = 4`; `string subject = 5`, at most 512 bytes; `repeated string refs = 6`, at most 8. |
| `GitShowCommit`, `GitShowCommitReply` | `string commit = 1`. The reply: `GitCommitInfo commit = 1`; `string body = 2`, at most 4 KiB; `repeated GitChange files = 3`, at most 300; `bool truncated = 4`. |
| `GitStage` | `repeated string paths = 1`, at most 500; `bool all = 2`; `bool unstage = 3`. |
| `GitDiscard` | `repeated string paths = 1`, at most 500; `bool all = 2`. |
| `GitDone` | Empty. |
| `GitCommit`, `GitCommitReply` | `string message = 1`, 1 to 4,096 bytes; `repeated string only_paths = 2`, at most 100. The reply: `string commit = 1`. |
| `GitMergeRef`, `GitMergeReply` | `string ref = 1`; `bool no_fast_forward = 2`; `string message = 3`, at most 4,096 bytes. The reply: `GitMergeOutcome outcome = 1`; `string commit = 2`; `repeated string conflicted = 3`. `GitMergeOutcome`: `UNSPECIFIED = 0`, `MERGED = 1`, `UP_TO_DATE = 2`, `CONFLICTS = 3`, prefixed `GIT_MERGE_OUTCOME_`. |
| `GitConflict`, `GitConflictReply` | `string path = 1`. The reply: `repeated ConflictPart parts = 1`; `bytes fingerprint = 2`; `bool too_large = 3`. `ConflictPart` has `oneof part { ConflictLines agreed = 1; ConflictBlock block = 2; }`. `ConflictLines` has `repeated string lines = 1`. `ConflictBlock` has `repeated string ours = 1; repeated string base = 2; repeated string theirs = 3`. |
| `GitResolve` | `string path = 1`; `bytes fingerprint = 2`; `repeated ConflictChoice choices = 3`, one per block; `bool mark_only = 4`. `ConflictChoice`: `UNSPECIFIED = 0`, `OURS = 1`, `THEIRS = 2`, `BOTH = 3`, prefixed `CONFLICT_CHOICE_`. |
| `GitFinishMerge` | `bool abort = 1`. |
| `MachineCall.kind` and `CallReply.result`, the small editor | Add the call arms `CreateEntry create_entry = 37`, `MoveEntry move_entry = 38` and `DeleteEntry delete_entry = 39`, and the reply arms `EntryDone create_entry = 37`, `EntryDone move_entry = 38` and `EntryDone delete_entry = 39`. `CreateEntry` has `string path = 1` and `EntryKind kind = 2`, a file or a folder. `MoveEntry` has `string from_path = 1` and `string to_path = 2`. `DeleteEntry` has `string path = 1` and `uint32 expected_entries = 2`, the number of entries the page showed for a folder, or 0 for a file. `EntryDone` is empty. `CallErrorKind` adds `CALL_ERROR_KIND_EXISTS` [12] and `CALL_ERROR_KIND_FOLDER_CHANGED` [13]. |

#### The public interface

`lgtm/v1/checkouts.proto` is new. It holds `FileService` and `GitService`.

| Call or message | Exact fields |
|---|---|
| `CheckoutRef` | `oneof place { string folder_id = 1; string agent_id = 2; }`. |
| `Checkout` | `CheckoutRef ref = 1`; `string label = 2`; `CheckoutKind kind = 3`; `optional string branch = 4`; `string client_id = 5`; `string client_name = 6`; `optional string agent_id = 7`; `optional string parent_ref = 8`; `bool read_only = 9`; `bool online = 10`; `string project_id = 11`. `CheckoutKind`: `UNSPECIFIED = 0`, `MAIN = 1`, `PROJECT = 2`, `TEAM = 3`, `WORKER = 4`, prefixed `CHECKOUT_KIND_`. |
| `FileService.ListCheckouts` | The request has `string project_id = 1` or `string repository_id = 2`. The response has `repeated Checkout checkouts = 1`. It only reads. |
| `FileService.ListFolder` | The request has `CheckoutRef checkout = 1` and `string path = 2`. The response has `repeated FileEntry entries = 1` and `bool truncated = 2`. `FileEntry`, `FileEntryKind` and `FileMark` have the fields and values of the link's `FolderEntry`, `EntryKind` and `GitMark`. It only reads. |
| `FileService.SearchFiles` | The request has `CheckoutRef checkout = 1`, `string query = 2` and `uint32 limit = 3`. The response has `repeated string paths = 1` and `bool truncated = 2`. It only reads. |
| `FileService.ReadFile` | The request has `CheckoutRef checkout = 1`, `string path = 2` and `uint64 offset = 3`. The response has `FileDetails details = 1`, `bytes data = 2`, at most 1,048,576 bytes from the offset, and `bool more = 3`. `FileDetails` has the fields of the link's `FileInfo`, and `FileKind` its values. It only reads. |
| `FileService.WriteFile` | The request has `CheckoutRef checkout = 1`, `string path = 2`, `bytes base_sha256 = 3` and `string text = 4`. The response has `bytes sha256 = 1`. Its read limit is 1 MiB and 4 KiB. |
| `FileService.CreateEntry`, `RenameEntry` and `DeleteEntry` | `CreateEntry` has `CheckoutRef checkout = 1`, `string path = 2` and `FileEntryKind kind = 3`. `RenameEntry` has `CheckoutRef checkout = 1`, `string from_path = 2` and `string to_path = 3`. `DeleteEntry` has `CheckoutRef checkout = 1`, `string path = 2` and `uint32 expected_entries = 3`. Each response is empty. `EXISTS` becomes `already_exists` with "The path already exists.", and `FOLDER_CHANGED` becomes `aborted` with "The folder changed since you opened it." |
| `GitService.GetGitStatus` | The request has `CheckoutRef checkout = 1`. The response has `GitStatus status = 1`, with the fields of the link's `GitStatusReply`, and `GitChange` and `GitMergeState` as in the link. It only reads. |
| `GitService.GetGitDiff` | The request has `CheckoutRef checkout = 1`, `string path = 2`, `DiffSide side = 3`, `optional string commit = 4` and `uint32 context = 5`. The response has `bool binary = 1`, `bool large = 2` and `string patch = 3`. It only reads. |
| `GitService.ListCommits` | The request has `CheckoutRef checkout = 1`, `optional string after = 2` and `uint32 limit = 3`. The response has `repeated GitCommitInfo commits = 1` and `bool more = 2`. It only reads. |
| `GitService.GetCommit` | The request has `CheckoutRef checkout = 1` and `string commit = 2`. The response has `GitCommitInfo commit = 1`, `string body = 2`, `repeated GitChange files = 3` and `bool truncated = 4`. It only reads. |
| `GitService.StageFiles` | The request has `CheckoutRef checkout = 1`, `repeated string paths = 2`, `bool all = 3` and `bool unstage = 4`. The response is empty. |
| `GitService.DiscardChanges` | The request has `CheckoutRef checkout = 1`, `repeated string paths = 2` and `bool all = 3`. The response is empty. |
| `GitService.CommitChanges` | The request has `CheckoutRef checkout = 1`, `string message = 2` and `repeated string only_paths = 3`. The response has `string commit = 1`. |
| `GitService.UpdateFromBase` | The request has `CheckoutRef checkout = 1`. The response has `GitMergeResult result = 1`: `GitMergeOutcome outcome = 1`, `string commit = 2` and `repeated string conflicted = 3`. |
| `GitService.CheckIntegration` | The request has `string team_id = 1`. The response has `repeated string blockers = 1`, each a fixed sentence. It only reads. |
| `GitService.IntegrateTeam` | The request has `string team_id = 1`. The response has `GitMergeResult result = 1`. |
| `GitService.GetConflict` | The request has `CheckoutRef checkout = 1` and `string path = 2`. The response has the fields of the link's `GitConflictReply`. It only reads. |
| `GitService.ResolveConflict` | The request has `CheckoutRef checkout = 1`, `string path = 2`, `bytes fingerprint = 3`, `repeated ConflictChoice choices = 4` and `bool mark_only = 5`. The response is empty. |
| `GitService.FinishMerge` | The request has `CheckoutRef checkout = 1` and `bool abort = 2`. The response has `optional string commit = 1`. |

Refusals: an unknown checkout, folder, agent or team gets `not_found`. A path that breaks a rule gets `invalid_argument` with "The path is not valid." The error kinds of a call become codes: `NOT_FOUND` is `not_found`, `OUTSIDE` is `invalid_argument` with "The path is not valid.", `READ_ONLY` is `failed_precondition`, `CHANGED` is `aborted`, `TOO_LARGE` is `resource_exhausted`, `DIRTY` and `NO_MERGE` are `failed_precondition`, and the others are `internal` with the call's detail.

### Sprint B

| File and message | Exact fields |
|---|---|
| `lgtm/v1/settings.proto`, new, `SettingsService` | `rpc WatchServiceSettings(WatchServiceSettingsRequest) returns (stream WatchServiceSettingsResponse)`; `rpc SetServiceSettings(SetServiceSettingsRequest) returns (SetServiceSettingsResponse)`; `rpc GetServerStatus(GetServerStatusRequest) returns (GetServerStatusResponse)`; `rpc CheckForUpdate(CheckForUpdateRequest) returns (CheckForUpdateResponse)`; `rpc RestartServer(RestartServerRequest) returns (RestartServerResponse)`. The watch, the status and the update check only read. |
| `ServiceSettings` | `uint64 revision = 1`; `bool remove_agent_credits = 2`; `string public_address = 3`; `GitHubAs github_as = 4`, named `GithubAs` in the contract on 2026-12-02 because the lint rules want its values prefixed `GITHUB_AS_`; field 5 is reserved; `optional GitMessagesModel git_messages = 6`; `bool terminals_enabled = 7`; `StallWatch stall = 8`; `bool phone_offer_dismissed = 9`; `bool first_run_done = 10`. Fields 7 to 10 are used from sprints C, D and E. `GitHubAs`: `UNSPECIFIED = 0`, `BOT = 1`, `OWNER = 2`, prefixed `GITHUB_AS_`; unspecified means the bot. |
| `GitMessagesModel` | `string harness = 1`; `string model_id = 2`; `optional string effort_id = 3`. |
| `WatchServiceSettingsRequest`, `WatchServiceSettingsResponse` | The request is empty. The response has `ServiceSettings settings = 1` and `string effective_public_address = 2`. The server sends the record on open and after each change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { ServiceSettingsViewList all = 1; ServiceSettingsView saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. `ServiceSettingsView` has `ServiceSettings settings = 1` and `string effective_public_address = 2`, and the list holds the one record. |
| `SetServiceSettingsRequest`, `SetServiceSettingsResponse` | The request has `uint64 base_revision = 1` and `ServiceSettings settings = 2`, whose revision is ignored. The response has `ServiceSettings settings = 1`. |
| `GetServerStatusResponse` | `string version = 1`; `uint32 contract = 2`; `google.protobuf.Timestamp started_at = 3`; `bool database_ok = 4`; `VaultState vault = 5`; `uint32 machines_online = 6`; `uint32 machines = 7`; `string data_folder = 8`; `string licence = 9`. `VaultState`: `UNSPECIFIED = 0`, `READY = 1`, `SEALED = 2`, `UNREACHABLE = 3`, prefixed `VAULT_STATE_`. The request is empty. |
| `CheckForUpdateResponse` | `UpdateCheck result = 1`; `string newest_version = 2`. `UpdateCheck`: `UNSPECIFIED = 0`, `UP_TO_DATE = 1`, `NEWER = 2`, `NO_SOURCE = 3`, `UNREADABLE = 4`, prefixed `UPDATE_CHECK_`. The request is empty. |
| `RestartServerRequest`, `RestartServerResponse` | Both are empty. |
| `lgtm/v1/projects.proto`, `ProjectService` | Add `rpc RestoreProject(RestoreProjectRequest) returns (RestoreProjectResponse)`, `rpc DeleteProject(DeleteProjectRequest) returns (DeleteProjectResponse)` and `rpc SetProjectSettings(SetProjectSettingsRequest) returns (SetProjectSettingsResponse)`. Each request has `string project_id = 1`. `RestoreProjectResponse` has `Project project = 1`. `DeleteProjectResponse` is empty. `SetProjectSettingsRequest` adds `ProjectSettings settings = 2`, and its response has `Project project = 1`. |
| `UpdateProjectRequest` | Add `optional string name` [3] and `optional string goal` [4]. An empty `merge_target` keeps the merge target. |
| `Project` | Add `ProjectSettings settings` [15]. |
| `ProjectSettings`, new | `optional bool agent_review = 1`; `optional uint32 full_rounds = 2`, 1 to 20; `optional uint32 stuck_points = 3`, 1 to 100; `optional uint32 lead_cap_points = 4`, 0 to 1,000; `bool auto_merge_fix = 5`, true for a new project; `optional bool remove_credits = 6`; `optional GitHubAs github_as = 7`; `optional string check_action = 8`; `optional string full_run_action = 9`; `bool nightly_full_run = 10`, true for a new project. Fields 8 to 10 are used from sprint F. |
| `lgtm/v1/clients.proto`, `ClientService` | Add `rpc SetClientAgentLimit(SetClientAgentLimitRequest) returns (SetClientAgentLimitResponse)`. The request has `string id = 1` and `uint32 limit = 2`, 1 to 64, or 0 to clear. The response is empty. |
| `Client` | Add `bool agent_limit_by_owner` [21]. |
| `lgtm/v1/checkouts.proto`, `GitService` | Add `rpc GenerateCommitMessage(GenerateCommitMessageRequest) returns (GenerateCommitMessageResponse)`. The request has `CheckoutRef checkout = 1`. The response has `string message = 1`. It takes no request key. |
| `lgtm/link/v1/commands.proto`, `MachineState` | Add `optional uint32 agent_limit` [4]. |
| `lgtm/link/v1/serve.proto`, new `GitIdentity` | `string name = 1`, 1 to 256 bytes; `string email = 2`, 3 to 254 bytes. |
| `GitCommit`, `GitMergeRef` | Add `optional GitIdentity identity` [3 and 4] to both, and `bool remove_credits` [5] to `GitMergeRef`. |
| `MachineCall`, `CallReply` | Add `GenerateText generate_text = 25` to the call and `GenerateTextReply generate_text = 25` to the reply. `GenerateText` has `string harness = 1`, `string model_id = 2`, `optional string effort_id = 3`, `string prompt = 4`, at most 57,344 bytes, and `optional string sign_in_id = 5`, from part 6. `GenerateTextReply` has `string text = 1`, at most 4 KiB. |
| `lgtm/link/v1/agents.proto`, `StartAgent` | Add `optional GitIdentity git_identity` [19] and `bool remove_credits` [20]. On 2026-12-02 the contract moved them from 18 and 19, because part 6 took 18 for `sign_in_id`. |
| `lgtm/link/v1/link.proto`, `LinkService` | Add `rpc GetPushToken(GetPushTokenRequest) returns (GetPushTokenResponse)`, a call beside the stream under the rules of `GetSignIn` of part 6. The request names a repository. The response holds the token of the account that pushes for it, valid for at most one hour, and its `GitIdentity`. Neither is stored or logged. |
| `lgtm/link/v1/folders.proto`, `MergeBranch` | Add `bool remove_credits` [7] and `optional GitIdentity identity` [8]. |

### Sprint C

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/serve.proto`, `MachineCall` and `CallReply` | Add the arms `OpenTerminal open_terminal = 26`, `AttachTerminal attach_terminal = 27`, `ResizeTerminal resize_terminal = 28` and `CloseTerminal close_terminal = 29`. The replies are `TerminalOpened` for 26 and 27, and `GitDone` for 28 and 29. |
| `OpenTerminal` | `string terminal_id = 1`; `string cwd = 2`, absolute; `uint32 cols = 3`; `uint32 rows = 4`. The call stays open while the terminal lives. The client sends output as `CallBytes`, whose offset is the terminal's output offset. The server sends input as `CallBytes`. The shell's end is a `CallEnd` with its exit code. |
| `AttachTerminal` | `string terminal_id = 1`; `uint64 offset = 2`. It takes the place of the terminal's open call after a new service stream. |
| `TerminalOpened` | `uint64 oldest_offset = 1`; `uint64 next_offset = 2`. |
| `ResizeTerminal` | `string terminal_id = 1`; `uint32 cols = 2`; `uint32 rows = 3`. |
| `CloseTerminal` | `string terminal_id = 1`. |
| `lgtm/v1/terminals.proto`, new, `TerminalService` | `WatchTerminals`, `OpenTerminal`, `AttachTerminal`, `WriteTerminal`, `ResizeTerminal`, `TakeOverTerminal`, `RenameTerminal` and `CloseTerminal`. `OpenTerminal`, `RenameTerminal` and `CloseTerminal` take a request key. The others take none. |
| `Terminal` | `string id = 1`; `string name = 2`; `TerminalPlace place = 3`; `string client_id = 4`; `string folder_label = 5`; `TerminalState state = 6`; `google.protobuf.Timestamp opened_at = 7`; `optional int32 exit_code = 8`. `TerminalState`: `UNSPECIFIED = 0`, `OPEN = 1`, `ENDED = 2`, prefixed `TERMINAL_STATE_`. |
| `TerminalPlace` | `oneof place { string project_id = 1; string repository_id = 2; string client_id = 3; }`; `optional CheckoutRef checkout = 4`. |
| `WatchTerminals` | The request is empty. The response has `repeated Terminal terminals = 1`, sent on open and after each change. An ended terminal stays in the list for 10 minutes. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { TerminalList all = 1; Terminal saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `OpenTerminal` | The request has `TerminalPlace place = 1`, `string name = 2`, `uint32 cols = 3` and `uint32 rows = 4`. The response has `Terminal terminal = 1`. |
| `AttachTerminal` | A server stream. The request has `string terminal_id = 1` and `uint64 offset = 2`. Each response has `oneof change { TerminalAttached attached = 1; TerminalOutput output = 2; bool holds_input = 3; TerminalEnd end = 4; }`. `TerminalAttached` has `string attach_id = 1`, `bool holds_input = 2` and `uint64 oldest_offset = 3`. `TerminalOutput` has `uint64 offset = 1` and `bytes data = 2`, at most 32,768 bytes. `TerminalEnd` has `optional int32 exit_code = 1`. |
| `WriteTerminal` | The request has `string terminal_id = 1`, `string attach_id = 2`, `uint64 sequence = 3` and `bytes data = 4`, 1 to 4,096 bytes. The response is empty. Its read limit is 8 KiB. |
| `ResizeTerminal` | The request has `string terminal_id = 1`, `string attach_id = 2`, `uint32 cols = 3` and `uint32 rows = 4`. The response is empty. |
| `TakeOverTerminal` | The request has `string terminal_id = 1` and `string attach_id = 2`. The response is empty. |
| `RenameTerminal` | The request has `string terminal_id = 1` and `string name = 2`. The response has `Terminal terminal = 1`. |
| `CloseTerminal` | The request has `string terminal_id = 1`. The response is empty. |

### Sprint D

| File and message | Exact fields |
|---|---|
| `lgtm/v1/settings.proto`, new `StallWatch` | `bool on = 1`, true by default; `uint32 worker_minutes = 2`, 1 to 240, 10 by default; `uint32 lead_minutes = 3`, 1 to 240, 20 by default; `uint32 assigned_minutes = 4`, 1 to 120, 5 by default; `bool wake_once = 5`, true by default; `uint32 replace_after = 6`, 1 to 9, 3 by default; `uint32 usage_wait_minutes = 7`, 1 to 120, 5 by default; `uint32 usage_tries = 8`, 0 to 99, 12 by default; `uint32 crash_restarts = 9`, 0 to 9, 1 by default; `uint32 team_idle_minutes = 10`, 5 to 1,440, 60 by default. The defaults are the mock's. |
| `lgtm/v1/workflows.proto`, new, `WorkflowService` | `ListWorkflows`, `GetWorkflowDefinition`, `ValidateWorkflow`, `SaveWorkflow` and `DeleteWorkflow`. The first three only read. |
| `WorkflowScope` | `UNSPECIFIED = 0`, `SHIPPED = 1`, `SERVICE = 2`, `REPOSITORY = 3`, prefixed `WORKFLOW_SCOPE_`. |
| `WorkflowEntry` | `WorkflowScope scope = 1`; `optional string repository_id = 2`; `string name = 3`; `uint32 version = 4`; `google.protobuf.Timestamp saved_at = 5`; `uint32 projects = 6`, the projects that use it now. |
| `ListWorkflows` | The request is empty. The response has `repeated WorkflowEntry entries = 1`. |
| `GetWorkflowDefinition` | The request has `WorkflowScope scope = 1`, `optional string repository_id = 2` and `optional uint32 version = 3`. The response has `Workflow workflow = 1`, `uint32 version = 2` and `repeated WorkflowVersion versions = 3`. `WorkflowVersion` has `uint32 version = 1` and `google.protobuf.Timestamp saved_at = 2`. |
| `ValidateWorkflow` | The request has `Workflow workflow = 1`. The response has `repeated WorkflowProblem problems = 1`, the existing message of `work.proto`. |
| `SaveWorkflow` | The request has `WorkflowScope scope = 1`, `optional string repository_id = 2`, `uint32 base_version = 3`, 0 for a new override, and `Workflow workflow = 4`. The response has `uint32 version = 1`. Its read limit is 200 KiB. |
| `DeleteWorkflow` | The request has `WorkflowScope scope = 1` and `optional string repository_id = 2`. The response is empty. |
| `lgtm/v1/work.proto`, `GetWorkflowResponse` | The field `file` names the scope's label in place of a file name. `WorkflowSource` keeps its values, and `WORKFLOW_SOURCE_SERVER` means the service's override. |
| `WorkflowPhase` | Add `repeated WorkflowBlock blocks = 7`, at most 32, in their order. A phase without blocks is one block. |
| `WorkflowBlock`, new | `string id = 1`, at most 64 bytes, unique among the blocks of the workflow; `string name = 2`; `AgentRole role = 3`, of `agents.proto`, any value but `UNSPECIFIED` and `REPOSITORY_AGENT`; `string steps = 4`. `work.proto` imports `agents.proto` for the role. |
| `WorkflowMove` | Add `string from_block_id = 6` and `string to_block_id = 7`, each a block of the move's phase on that side, or empty for the phase as a whole. |

The item s2-rest-D-S2-2 added the last three rows on 2026-12-02 and amended the contract in place. The workflow file uses the same names, so a file of the shipped build loop stays valid.

### Sprint E

| File and message | Exact fields |
|---|---|
| `lgtm/v1/notifications.proto`, new, `NotificationService` | `WatchNotificationSettings`, `SetNotificationSettings`, `SendTestNotification`, `WatchNotifications`, `RetryNotification` and `MarkNotificationsRead`. The two watches only read. `SendTestNotification` takes no request key. |
| `NotificationSettings` | `uint64 revision = 1`; `NtfyCarrier ntfy = 2`; `repeated NotifyEvent events = 3`, the events that are on; `QuietHours quiet = 4`. Email has no field, by the owner's decision of 2026-12-02. |
| `NtfyCarrier` | `bool enabled = 1`; `string server = 2`; `string topic = 3`; `bool token_set = 4`. |
| `QuietHours` | `bool on = 1`; `string start = 2` and `string end = 3`, as `HH:MM`; `string time_zone = 4`; `bool urgent_bypass = 5`. |
| `NotifyEvent` | `UNSPECIFIED = 0`, `QUESTION = 1`, `APPROVAL = 2`, `MERGE = 3`, `AGENT_FAILED = 4`, `SPRINT_DONE = 5`, `ACCOUNT_LIMIT = 6`, `POST_WAITING = 7`, prefixed `NOTIFY_EVENT_`. |
| `WatchNotificationSettings` | The request is empty. The response has `NotificationSettings settings = 1`. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { NotificationSettingsList all = 1; NotificationSettings saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `SetNotificationSettings` | The request has `uint64 base_revision = 1`, `NotificationSettings settings = 2`, `optional string ntfy_token = 3` and `bool clear_ntfy_token = 4`. The response has `NotificationSettings settings = 1`. A token is at most 512 bytes. |
| `SendTestNotification` | The request has `NotifyCarrier carrier = 1`. The response has `bool accepted = 1` and `string reason = 2`. `NotifyCarrier`: `UNSPECIFIED = 0`, `NTFY = 1`, prefixed `NOTIFY_CARRIER_`. A later carrier adds a value. |
| `Notification` | `string id = 1`; `NotifyEvent event = 2`; `string title = 3`, at most 256 bytes; `string route = 4`, a route of the website; `google.protobuf.Timestamp created_at = 5`; `bool read = 6`; `DeliveryState state = 7`; `repeated Delivery deliveries = 8`. `Delivery` has `NotifyCarrier carrier = 1`, `DeliveryState state = 2`, `string reason = 3` and `google.protobuf.Timestamp at = 4`. `DeliveryState`: `UNSPECIFIED = 0`, `PENDING = 1`, `SENT = 2`, `HELD = 3`, `FAILED = 4`, `NO_CARRIER = 5`, prefixed `DELIVERY_STATE_`. |
| `WatchNotifications` | The request is empty. The response has `repeated Notification notifications = 1`, the newest 200, sent on open and after each change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { NotificationList all = 1; Notification saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `RetryNotification` | The request has `string id = 1`. The response is empty. |
| `MarkNotificationsRead` | The request has `repeated string ids = 1` and `bool all = 2`. The response is empty. |

The first run needs no other change of the contract.

### Sprint F

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/actions.proto`, new, `RunAction` | `string run_id = 1`; `string checkout_path = 2`; `string commit = 3`; `string file = 4`, relative; `string branch = 5`. Expires after 2 minutes. Done means the run started. |
| `CancelActionRun` | `string run_id = 1`. Expires after 2 minutes. |
| `ActionRunStarted` | `string run_id = 1`; `repeated ActionJobPlan jobs = 2`. `ActionJobPlan` has `string id = 1`, `string name = 2` and `repeated string steps = 3`, at most 64 jobs of 64 steps. |
| `ActionStepChanged` | `string run_id = 1`; `uint32 job = 2`; `uint32 step = 3`; `RunState state = 4`; `optional int32 exit_code = 5`. |
| `ActionRunEnded` | `string run_id = 1`; `RunState outcome = 2`; `string reason = 3`, at most 512 bytes; `optional TestCounts tests = 4`. |
| `RunState` | `UNSPECIFIED = 0`, `QUEUED = 1`, `RUNNING = 2`, `PASSED = 3`, `FAILED = 4`, `CANCELLED = 5`, `ERRORED = 6`, `SKIPPED = 7`, prefixed `RUN_STATE_`. |
| `TestCounts` | `uint32 passed = 1`; `uint32 failed = 2`; `uint32 skipped = 3`; `repeated TestFailure failures = 4`, at most 50. `TestFailure` has `string name = 1`, `string file = 2` and `string message = 3`. |
| `commands.proto`, `Command.action` | Add `RunAction run_action` [50] and `CancelActionRun cancel_action_run` [51]. On 2026-12-02 the contract moved them from 45 and 46, after parts 6 and 8. |
| `lgtm/link/v1/tools.proto`, `CallToolRequest.tool` and `CallToolResponse.result` | Add `RunActionRequest run_action` [50] and `RunActionResult run_action` [50] on 2026-12-02, amending link revision 4 in place. Every working agent with tools can call it. The request has `string path = 1` for the action file and `string commit = 2` for the full Git commit identifier of the caller's checkout. The result has `string run_id = 1` for the run accepted by the queue. The outcome reaches the caller as a notice. |
| `events.proto`, `Event.report` | Add `ActionRunStarted action_run_started` [50], `ActionStepChanged action_step_changed` [51] and `ActionRunEnded action_run_ended` [52]. On 2026-12-02 the contract moved them from 46 to 48, after parts 6 and 8. |
| `serve.proto`, `MachineCall` and `CallReply` | Add `ListActions list_actions = 30`, `ReadActionLog read_action_log = 31` and `GitDiffStat git_diff_stat = 32`. `ListActions` is empty, and its reply `ListActionsReply` has `repeated ActionFile actions = 1`. `ReadActionLog` has `string run_id = 1`, `uint32 job = 2`, `uint32 step = 3`, `uint64 offset = 4` and `uint64 length = 5`, at most 262,144; its reply `FileInfo` precedes the bytes. `GitDiffStat` has `string base_ref = 1` and `string head_ref = 2`; its reply `GitDiffStatReply` has `uint32 files = 1`, `uint64 added = 2` and `uint64 deleted = 3`. |
| `ActionFile` | `string path = 1`; `string name = 2`; `repeated string trigger_lines = 3`, at most 32; `repeated ActionJob jobs = 4`; `repeated string unsupported = 5`. `ActionJob` has `string id = 1`, `string name = 2`, `repeated string needs = 3` and `repeated ActionStep steps = 4`. `ActionStep` has `string name = 1`, `optional string run = 2`, at most 2 KiB, `optional string uses = 3` and `bool supported = 4`. The reply is cut to fit the message. |
| `lgtm/v1/actions.proto`, new, `ActionService` | `ListActions`, `RunAction`, `CancelActionRun`, `WatchActionRuns`, `ReadActionLog` and `GetMergeEvidence`. `RunAction` and `CancelActionRun` take a request key. |
| `ListActions` | The request has `string project_id = 1` or `string repository_id = 2`. The response has `repeated ActionFile actions = 1`, with the fields of the link's. |
| `RunAction` | The request has `string project_id = 1` or `string repository_id = 2`, and `string path = 3`. The response has `ActionRun run = 1`. |
| `CancelActionRun` | The request has `string run_id = 1`. The response is empty. |
| `ActionRun` | `string id = 1`; `string project_id = 2`; `string repository_id = 3`; `string path = 4`; `string name = 5`; `string commit = 6`; `string branch = 7`; `RunState state = 8`; `string reason = 9`; `google.protobuf.Timestamp created_at = 10`; `optional google.protobuf.Timestamp started_at = 11`; `optional google.protobuf.Timestamp ended_at = 12`; `optional TestCounts tests = 13`; `repeated RunJob jobs = 14`; `string client_id = 15`; `ActionRole role = 16`. `RunJob` has `string id = 1`, `string name = 2`, `RunState state = 3` and `repeated RunStep steps = 4`. `RunStep` has `string name = 1`, `RunState state = 2`, `optional int32 exit_code = 3`, `optional google.protobuf.Timestamp started_at = 4` and `optional google.protobuf.Timestamp ended_at = 5`. `ActionRole`: `UNSPECIFIED = 0`, `CHECK = 1`, `FULL_RUN = 2`, prefixed `ACTION_ROLE_`. `RunState` and `TestCounts` repeat the link's. |
| `WatchActionRuns` | The request has `string project_id = 1` or `string repository_id = 2`. The response has `repeated ActionRun runs = 1`, the newest 200, sent on open and after each change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { ActionRunList all = 1; ActionRun saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `ReadActionLog` | The request has `string run_id = 1`, `uint32 job = 2`, `uint32 step = 3` and `uint64 offset = 4`. The response has `bytes data = 1`, at most 262,144 bytes, `uint64 size = 2` and `bool gone = 3`. |
| `GetMergeEvidence` | The request has `string project_id = 1`. The response has `string branch = 1`, `string head = 2`, `string target = 3`, `optional ActionRun full_run = 4`, `bool full_run_on_head = 5`, `optional ReviewEvidence review = 6`, `uint32 files = 7`, `uint64 added = 8` and `uint64 deleted = 9`. `ReviewEvidence` has `string sprint_id = 1`, `uint32 round = 2`, `string verdict = 3` and `uint32 grade = 4`. |

### Sprint G

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/previews.proto`, new, `RunPreview` | `string preview_id = 1`; `string checkout_path = 2`; `string command = 3`; `uint32 port = 4`. Expires after 2 minutes. Done means the process started. |
| `StopPreviewCommand` | `string preview_id = 1`. Expires after 2 minutes. |
| `PreviewObserved` | `string preview_id = 1`; `PreviewRunState state = 2`; `string error = 3`, at most 2 KiB. `PreviewRunState`: `UNSPECIFIED = 0`, `STARTING = 1`, `RUNNING = 2`, `STOPPED = 3`, `FAILED = 4`, prefixed `PREVIEW_RUN_STATE_`. |
| `commands.proto`, `Command.action` | Add `RunPreview run_preview` [52] and `StopPreviewCommand stop_preview` [53]. On 2026-12-02 the contract moved them from 47 and 48. |
| `events.proto`, `Event.report` | Add `PreviewObserved preview_observed` [53]. On 2026-12-02 the contract moved it from 49. |
| `serve.proto`, `MachineCall` and `CallReply` | Add `HttpExchange http_exchange = 33` and `StatMap stat_map = 34`. `HttpExchange` has `string preview_id = 1`, `string method = 2`, `string target = 3`, at most 8 KiB, and `repeated HttpHeader headers = 4`, at most 100 of at most 8 KiB each; the request body follows as `CallBytes`. Its reply `HttpResponseHead` has `uint32 status = 1` and `repeated HttpHeader headers = 2`; the body follows as `CallBytes`. `HttpHeader` has `string name = 1` and `string value = 2`. `StatMap` is empty; its reply `MapStat` has `bool exists = 1`, `uint64 size = 2`, `google.protobuf.Timestamp modified_at = 3` and `optional MapCounts counts = 4`, with `google.protobuf.Timestamp generated_at = 1`, `optional uint32 files = 2`, `optional uint32 lines = 3`, `optional uint32 parts = 4` and `optional uint32 links = 5`. |
| `lgtm/v1/map.proto`, `lgtm/v1/preview.proto` | No change of fields. The comments name the display ports. |

### Sprint H

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/tools.proto`, `CallToolRequest.tool` | Add `RecordMocksRequest record_mocks` [42], `RecordDesignRequest record_design` [43] and `ReplyOnMockupRequest reply_on_mockup` [49]. `CallToolResponse.result` adds `RecordMocksResult record_mocks` [42], `RecordDesignResult record_design` [43] and `ReplyOnMockupResult reply_on_mockup` [49]. The third arm was added on 2026-12-02 by item s2-rest-H-2, amending link revision 4 in place. |
| `RecordMocksRequest` | `string commit = 1`; `repeated MockScreenRecord screens = 2`, at most 64; `repeated MockComponentRecord components = 3`, at most 128; `repeated MockFieldRecord fields = 4`, at most 256; `string note = 5`, at most 4 KiB; `string design_file = 6`, the path of the mockups' OpenPencil file, empty without one. The whole request is at most 60 KiB. |
| `MockScreenRecord` | `string id = 1`, 1 to 64 bytes of lowercase letters, digits and `-`; `string name = 2`; `ScreenKind kind = 3`; `string path = 4`; `string note = 5`; `repeated MockStateRecord states = 6`, at most 16, each with `string name = 1` and `string path = 2`. `ScreenKind`: `UNSPECIFIED = 0`, `PHONE = 1`, `DESKTOP = 2`, prefixed `SCREEN_KIND_`. |
| `MockComponentRecord` | `string id = 1`; `string name = 2`; `bool real = 3`; `string demo_path = 4`; `string source_path = 5`; `string note = 6`; `repeated string screen_ids = 7`, each one of the request's screens. |
| `ReplyOnMockupRequest` | `string comment_id = 1`; `string text = 2`, 1 to 4,096 bytes; `optional uint32 rev = 3`, a revision of the comment's screen, never under a comment on the whole design. `ReplyOnMockupResult` has `string comment_id = 1`. |
| `MockFieldRecord` | `string entity = 1`; `string name = 2`; `string sample = 3`; `FieldMatch match = 4`; `string note = 5`; `repeated string screen_ids = 6`. `FieldMatch`: `UNSPECIFIED = 0`, `MATCHES = 1`, `DIFFERS = 2`, `NEW = 3`, `UNCHECKED = 4`, prefixed `FIELD_MATCH_`. |
| `RecordMocksResult` | `uint32 revision = 1`; `repeated string changed_screens = 2`. |
| `RecordDesignRequest` | `string commit = 1`; `string file = 2`, the path of the OpenPencil file; `repeated DesignFlowRecord flows = 3`, at most 64, each with `string screen = 1`, `string state = 2` and `string path = 3`; `repeated DesignComponentRecord components = 4`, at most 128, each with `string name = 1`, `string group = 2`, `repeated string rows = 3`, `repeated string columns = 4`, `string property = 5` and `string demo_path = 6`; `repeated DesignValueRecord values = 5`, at most 512, each with `DesignGroup group = 1`, `string name = 2`, `string design_value = 3` and `string website_value = 4`. `DesignGroup`: `UNSPECIFIED = 0`, `PALETTE = 1`, `TYPE = 2`, `SPACE = 3`, `SHAPE = 4`, `MOTION = 5`, `ICONS = 6`, prefixed `DESIGN_GROUP_`. |
| `RecordDesignResult` | `uint64 revision = 1`. |
| `ToolRefusalKind` | Add `MOCK_PATH_MISSING` [46] and `UNKNOWN_MOCK_COMMENT` [52]. |
| `serve.proto`, `WriteFile` | Add `bool design_file = 4`: a save of the design editor, any bytes of at most 64 MiB, which the main checkout accepts. |
| `serve.proto`, `MachineCall` and `CallReply` | Add `ResolveObjects resolve_objects = 35` and `StatFile stat_file = 36`. `ResolveObjects` has `string commit = 1` and `repeated string paths = 2`, at most 600; its reply `ResolvedObjects` has `repeated string objects = 1`, in the same order, empty for a missing path. `StatFile` has `string path = 1`; its reply is `FileInfo`. |
| `lgtm/v1/mockups.proto`, new, `MockupService` | `WatchMockups`, `OpenMockFrame`, `ReleaseMockFrame`, `ApproveScreen`, `ApproveDesign`, `SendMockFeedback`, `MarkMockChangesSeen`, `WatchDesignFile`, `CreateDesignFile` and `OpenDesignEditor`. The watches and the frames only read. |
| `WatchMockups` | The request has `string project_id = 1` or `string repository_id = 2`. The response has `MockupState state = 1`, sent on open and after each change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { MockupStateList all = 1; MockupState saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `MockupState` | `uint32 revision = 1`; `string commit = 2`; `optional google.protobuf.Timestamp approved_at = 3`; `repeated MockScreen screens = 4`; `repeated MockChange changes = 5`; `repeated MockComponent components = 6`; `repeated MockField fields = 7`; `string note = 8`; `repeated ScreenUse uses = 9`; `repeated MockComment comments = 10`, the comments on the whole design with their replies. |
| `MockScreen` | `string id = 1`; `string name = 2`; `ScreenKind kind = 3`; `MockStatus status = 4`; `uint32 rev = 5`; `google.protobuf.Timestamp updated_at = 6`; `string note = 7`; `repeated string states = 8`; `repeated MockComment comments = 9`. `MockStatus`: `UNSPECIFIED = 0`, `DRAFT = 1`, `CHANGED = 2`, `APPROVED = 3`, prefixed `MOCK_STATUS_`. `MockComment` has `string text = 1`, `google.protobuf.Timestamp at = 2`, `string id = 3`, `string agent_id = 4`, empty for the owner, `string reply_to = 5`, empty for the owner's comment, and `optional uint32 rev = 6`. |
| `MockChange` | `string id = 1`; `string screen_id = 2`; `uint32 from_rev = 3`; `uint32 to_rev = 4`; `google.protobuf.Timestamp at = 5`; `string agent_id = 6`; `bool seen = 7`. |
| `MockComponent` | `string id = 1`; `string name = 2`; `bool real = 3`; `repeated string screen_ids = 4`; `string note = 5`; `bool has_demo = 6`. |
| `MockField` | The fields of `MockFieldRecord`. |
| `ScreenUse` | `string screen_id = 1`; `repeated string project_ids = 2`. |
| `OpenMockFrame` | The request has `string project_id = 1` or `string repository_id = 2`, `string screen_id = 3` or `string component_id = 4`, `optional string state = 5` and `optional uint32 rev = 6`. The response has `MapFrame frame = 1`, the existing message. |
| `ReleaseMockFrame` | The request has `string id = 1`. The response is empty. |
| `ApproveScreen` | The request has `string project_id = 1`, `string screen_id = 2` and `uint32 rev = 3`, the screen's revision that the owner saw. The response is empty. |
| `ApproveDesign` | The request has `string project_id = 1` and `uint32 revision = 2`, the mockups' revision that the owner saw. The response is empty. |
| `SendMockFeedback` | The request has `string project_id = 1`, `optional string screen_id = 2` and `string text = 3`, 1 to 4,096 bytes. The response is empty. |
| `MarkMockChangesSeen` | The request has `string project_id = 1` and `repeated string change_ids = 2`. The response is empty. |
| `WatchDesignFile` | The request has `string repository_id = 1`. The response has `DesignFile file = 1`: `bool exists = 1`, `string path = 2`, `optional google.protobuf.Timestamp modified_at = 3`, `string commit = 4`, and the flows, components and values of `RecordDesignRequest` as fields 5, 6 and 7. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { DesignFileList all = 1; DesignFile saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `CreateDesignFile` | The request has `string repository_id = 1`. The response is empty. |
| `OpenDesignEditor` | The request has `string project_id = 1` or `string repository_id = 2`. A project opens the `design_file` of its newest mockups, and a repository its recorded design file. The response has `MapFrame frame = 1`. |

### Sprint I

The contract item s2-contract-2 wrote this table on 2026-12-02, because the design had none. The numbers are the contract's.

| File and message | Exact fields |
|---|---|
| `lgtm/v1/settings.proto`, `ServiceSettings` | Add `string workspace_folder = 11`, an absolute path of at most 4,096 bytes, empty for none, and `bool need_to_know = 12`, the default of a new team. The permission level of new agents is not a new field: it is `PermissionSettings.lead_level` of `RequestService`, which the website already shows in Settings → Defaults. |
| `lgtm/v1/work.proto`, `Team` | Add `bool need_to_know = 9`. A new team takes `ServiceSettings.need_to_know`. |
| `lgtm/v1/work.proto`, `WorkService` | Add `rpc SetTeamNeedToKnow(SetTeamNeedToKnowRequest) returns (SetTeamNeedToKnowResponse)`, which requires `Lgtm-Request-Key`. The request has `string team_id = 1` and `bool on = 2`. The response has `Team team = 1`. A deleted team gets `failed_precondition`. |
| `lgtm/v1/projects.proto`, `ProjectSettings` | Add `optional string new_agents_client_id = 11`, "Runs on", absent for the lead's machine `Project.client_id`; `LeadGrant lead_may_plan = 12`; `LeadGrant lead_may_start = 13`. |
| `LeadGrant`, new | `LeadGrantSetting setting = 1`; `bool granted = 2`, true after the owner accepted a lead's request for the grant, until the owner withdraws it. `LeadGrantSetting`: `UNSPECIFIED = 0`, which means allowed, `ALLOWED = 1`, `DENIED = 2`, `ASK = 3`, prefixed `LEAD_GRANT_SETTING_`, as the mock's three choices "Allowed", "Not allowed" and "Always ask for permission". |
| `lgtm/v1/requests.proto`, `Request` | Add `optional string recommendation = 16`, at most 1,024 bytes; `optional string rationale = 17`, at most 4,096 bytes; `repeated string references = 18`, at most 16 of at most 1,024 bytes; `optional string task_id = 19`; `optional string sprint_id = 20`, the sprint of that task; `optional uint32 statement = 21`; `LeadGrantKind grant = 22`. `LeadGrantKind`: `UNSPECIFIED = 0`, `PLAN = 1`, `START_WORK = 2`, prefixed `LEAD_GRANT_KIND_`. |
| `AnswerRequestRequest.answer`, `RequestAnswer.answer` | Add `bool accept = 6` to the request and `bool accepted = 5` to the stored answer. "Accept" answers with the recommendation, or records the grant. A request without either gets `invalid_argument`. |
| `lgtm/link/v1/tools.proto`, `CallToolRequest.tool` and `CallToolResponse.result` | Add `AskOwnerRequest ask_owner = 48` and `AskOwnerResult ask_owner = 48`. The tool belongs to every agent with tools. |
| `AskOwnerRequest`, new | `string question = 1`, nonblank, at most 2,048 bytes; `string header = 2`, at most 128 bytes; `repeated QuestionOption options = 3`, at most 8, of `requests.proto`; `bool multiple = 4`; `optional string recommendation = 5`; `optional string rationale = 6`; `repeated string references = 7`; `optional string task_id = 8`; `optional uint32 statement = 9`; `LeadGrantKind grant = 10`, a copy of the public enum, which only a lead names. A recommendation that equals an option's label makes "Accept" choose that option. |
| `AskOwnerResult`, new | `string request_id = 1`. The tool returns at once, because a call beside the stream is unary, and the owner's answer reaches the agent as a message of the server. |
| `ToolRefusalKind` | Add `TOOL_REFUSAL_KIND_GRANT_NEEDED = 50`, for a setting of "ask" without the grant, and `TOOL_REFUSAL_KIND_GRANT_DENIED = 51`, for a setting of "not allowed". |

No tool of a harness's own, such as Claude Code's question tool, can carry a recommendation, so a question that a harness asks keeps the fields of sprint I empty. The tool `ask_owner` is the asking tool that item s2-rest-I-C serves in `tools.go` and `codex_tools.go`.

### Sprint J

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/labels.proto`, new, `FileLabels` | A command. `string folder_id = 1`, the repository's main checkout; `uint64 revision = 2`; `repeated LabeledPath paths = 3`, at most 2,000. `string checkout_path = 4`, the absolute path of that folder on the machine, at most 8,192 bytes, added on 2026-12-02 because the client knows no folder identifiers. `LabeledPath` has `string path = 1`, relative to the repository's root, and `FileLabel label = 2`. `FileLabel`: `UNSPECIFIED = 0`, `PERSONAL = 1`, `SCRATCH = 2`, prefixed `FILE_LABEL_`. Done means the client stored the revision and wrote `info/exclude`. |
| `lgtm/link/v1/commands.proto`, `Command.action` | Add `FileLabels file_labels` [54]. |
| `lgtm/link/v1/serve.proto` | Add the call arms `ListArchive list_archive` [40] and `RestoreArchived restore_archived` [41], each naming a repository by its folder, with their replies: `ListArchiveReply` has `repeated ArchivedFile files = 1`, at most 2,000, where `ArchivedFile` has `string path = 1`, `uint64 size = 2` and `google.protobuf.Timestamp changed_at = 3`; `RestoreArchived` has `string path = 1`, and its reply is `EntryDone`. |
| `lgtm/link/v1/tools.proto` | Add `RequestPersonalFileRequest request_personal_file` [44, in both `CallToolRequest` and `CallToolResponse`] with `string path = 1`, and its result `RequestPersonalFileResult` with `string copy_path = 1`. The request of the permissions design gains the action `PERSONAL_FILE` [8, in the link's and the website's `RequestAction`]. |
| `lgtm/v1/checkouts.proto`, `FileService` | Add `SetFileLabel`, whose request has `string repository_id = 1`, `string path = 2` and `FileLabel label = 3`, where `UNSPECIFIED` removes the label; `WatchFileLabels`, whose request has `string repository_id = 1` and whose response has `repeated LabeledPath paths = 1`, which the contract of 2026-12-02 gives the shared watch shape with `LabeledPathList all = 1`, `LabeledPath saved = 2` and the path as `removed_id = 3`; `ListArchive` and `RestoreArchived`, each with a `CheckoutRef` of the main checkout. `FileEntry` adds `FileLabel label` [5] and `bool tracked` [6]. A "Scratch" label on a tracked path gets `failed_precondition` with "The file is in Git." |

## Work items

The rule of 2026-11-30 holds: each item is built from this design, its builder writes the few tests it needs first, and one reviewer of the other vendor checks it.
"Waits for" names the only items that an item waits for.
A file named with "only" may be edited only for what the row says.
Each sprint's contract item comes first, and every other item of the sprint waits for it.
New files of the server and the client include their tests.

### Sprint A: Files and Git

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-A-K | Contract | The contract of sprint A, with the generated code. | New `src/contracts/proto/lgtm/link/v1/serve.proto` and `src/contracts/proto/lgtm/v1/checkouts.proto`; `src/contracts/proto/lgtm/link/v1/link.proto` (the call only); the generated code under `src/contracts/gen/`; the generation list in `scripts/` | Nothing |
| s2-rest-A-S | Server | The hub of service streams, the receipts of changing calls, the limits, the resolution of a checkout, `FileService` with the creating, renaming and deleting of entries, `GitService`, the blockers of an integration, and the notices to agents. | New `src/server/internal/machinecalls/{hub,receipts,limits}.go`; new `src/server/internal/checkouts/{service,resolve,files,git,integrate}.go`; `src/server/internal/link/service.go` (the `Serve` handler only); `src/server/internal/api/server.go` (the two services, their procedures and read limits); `src/server/internal/app/start.go` (wiring) | s2-rest-A-K |
| s2-rest-A-C | Client | The service stream after each Welcome, the dispatch of calls with credit and receipts, the check of a checkout and of a path, and every Files and Git call, with `CreateEntry`, `MoveEntry` and `DeleteEntry`. | New `src/client/internal/serve/{stream,dispatch,receipts}.go`; new `src/client/internal/checkout/{paths,files,git,conflicts}.go`; `src/client/internal/link/session.go` (opening the service stream only); `src/client/internal/link/filter.go` (the bounds of the new messages); `src/client/internal/state/folder.go` (the lookup of a known checkout only); `src/client/internal/app/client.go` (wiring) | s2-rest-A-K |
| s2-rest-A-W | Website | Files and Git of a project and of a repository on the Go server: checkouts, folders, search, reading, editing, saving, the conflict of a save, creating, renaming and deleting files and folders, the commit of one file, downloads, status, diffs, history, stage, discard, commit, update, integration with blockers, conflicts, the project's merge, and the offline state. | `src/frontend/src/screens/files.tsx`, `src/frontend/src/screens/git.tsx`, `src/frontend/src/editor.tsx`, `src/frontend/src/app.tsx` (the tabs Files and Git only), `src/frontend/src/screens/repo.tsx` (the tabs Files and Git only), new `src/frontend/src/server/checkouts.ts`, `src/frontend/src/server/api.ts` (the two clients), `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/files-git.spec.ts` | s2-rest-A-K. Browser checks wait for s2-rest-A-S. |
| s2-rest-A-X | Stack | The paired checks A1 to A8, and the proxy rule that lets the service stream stay open. | New `src/linktest/stage_two_rest_a_{fixture,files,git,safety}_test.go`; `deploy/Caddyfile` (the time limit of `Serve` only) | s2-rest-A-S, s2-rest-A-C, s2-rest-A-W |

### Sprint B: settings of the service and of a project

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-B-K | Contract | The contract of sprint B. | New `src/contracts/proto/lgtm/v1/settings.proto`; `src/contracts/proto/lgtm/v1/{projects,clients,checkouts}.proto`; `src/contracts/proto/lgtm/link/v1/{serve,commands,agents,folders}.proto`; the generated code; the generation list | s2-rest-A-K |
| s2-rest-B-S | Server | `SettingsService` with its record, the public address in tokens, the status, the update check and the restart; the identity and the removal of credits in starts, merges and the owner's Git calls; the generated message; the project's name, goal, restore, deletion and settings, with the copy of a sprint's workflow and the automatic merge of a fix sprint; the agent limit. | New `src/server/internal/settings/{service,store,status,restart,migrate}.go` and `src/server/internal/settings/migrations/0001_settings.sql`; `src/server/internal/projects/project_settings.go`, `src/server/internal/projects/merge.go` (credits and identity only) and a new `src/server/internal/projects/migrations/0008_project_settings.sql`; `src/server/internal/board/sprints.go` (the copy with the project's values, and the automatic merge only); `src/server/internal/machines/{service,store,tokens}.go` (the limit and the address in tokens only) and a new `src/server/internal/machines/migrations/0004_agent_limit.sql`; `src/server/internal/agents/workers.go` and `src/server/internal/agents/lead.go` (identity and credits in a start only); `src/server/internal/checkouts/git.go` (identity, credits and the generated message); `src/server/internal/config/config.go` (`LGTM_RELEASE_URL`); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-B-K, s2-rest-A-S |
| s2-rest-B-C | Client | First, a confirmation on the pinned Claude Code release of the setting that turns off its credit lines, written into the result file. Then: the identity in an agent's environment, the credit setting in the agent's harness folder, the removal of credit lines from merge messages, the limit of `MachineState`, and `GenerateText`. | `src/client/internal/runner/runner.go` (the limit only), `src/client/internal/runner/describe.go` (`GenerateText` reuses the description session), new `src/client/internal/runner/generate.go`, `src/client/internal/runner/harness_profile.go` (the credit setting), `src/client/internal/link/runner_commands.go` (identity and credits of a start), `src/client/internal/folders/merge.go` (credits and identity), `src/client/internal/link/commands.go` (the limit of `MachineState`), `src/client/internal/checkout/git.go`, `src/client/internal/link/filter.go` | s2-rest-B-K, s2-rest-A-C |
| s2-rest-B-W | Website | Settings → Defaults, Remote access, Git messages, Connections and About on the Go server; "Generate" in Git; the agent limit on Machines; a project's General page with name, goal, archive, restore and delete; a project's Workflow page with review and merging; archived projects in All projects. | `src/frontend/src/screens/service.tsx` (those sections, `Machines` and the project's settings only), `src/frontend/src/screens/workflow.tsx` (`WorkflowSettings` only), `src/frontend/src/app.tsx` (`RealProjectGeneral` and the Settings pages of a project only), `src/frontend/src/screens/home.tsx` (archived projects only), `src/frontend/src/screens/git.tsx` ("Generate" only), new `src/frontend/src/server/settings.ts`, `src/frontend/src/server/sync.ts` (the removed arm of a deleted project only), `src/frontend/src/server/api.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/settings.spec.ts` | s2-rest-B-K, s2-rest-A-W. Browser checks wait for s2-rest-B-S. |
| s2-rest-B-X | Stack | The paired checks B1 to B6. | New `src/linktest/stage_two_rest_b_{fixture,settings,projects}_test.go`; `src/linktest/testdata/stand-in/` (a reply to a generation prompt only) | s2-rest-B-S, s2-rest-B-C, s2-rest-B-W |

### Sprint C: terminals

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-C-K | Contract | The contract of sprint C. | `src/contracts/proto/lgtm/link/v1/serve.proto`; new `src/contracts/proto/lgtm/v1/terminals.proto`; the generated code; the generation list | s2-rest-B-K |
| s2-rest-C-S | Server | `TerminalService`, the records of terminals, the passing of bytes, the holder of the input, the attachments after a new service stream, the switch, and the 5-minute end. | New `src/server/internal/terminals/{service,store,attach,migrate}.go` and `src/server/internal/terminals/migrations/0001_terminals.sql`; `src/server/internal/machinecalls/hub.go` (a long call that a new stream takes over); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-C-K, s2-rest-B-S |
| s2-rest-C-C | Client | Shells under pseudo-terminals with `github.com/creack/pty` 1.1.24, the ring of output, input, sizes, the limit of 8, the keepers that hold shells across a restart of the client, and the agents' terminals through `terminal/create`. | New `src/client/internal/terminal/{shell,ring}.go`; `src/client/internal/serve/dispatch.go`; `src/client/internal/link/filter.go`; `go.mod` and `go.sum` (the one module) | s2-rest-C-K, s2-rest-A-C |
| s2-rest-C-W | Website | The terminal panel and the Terminal entry on the Go server, the sessions of a place, xterm.js 5.5.0, the extra keys, the read-only state and "Take over", reattachment, the switch in Remote access, and "Paste in terminal". | `src/frontend/src/screens/terminal.tsx`, `src/frontend/src/terminal-launch.tsx`, `src/frontend/src/app.tsx` (the panel and the sidebar entry only), `src/frontend/src/screens/repo.tsx` (the panel only), `src/frontend/src/thread.tsx` ("Paste in terminal" only), `src/frontend/src/screens/service.tsx` (the switch only), new `src/frontend/src/server/terminals.ts`, `src/frontend/src/server/api.ts`, `src/frontend/package.json` and `pnpm-lock.yaml` (`@xterm/xterm` only), `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/terminals.spec.ts` | s2-rest-C-K, s2-rest-B-W. Browser checks wait for s2-rest-C-S. |
| s2-rest-C-X | Stack | The paired checks C1 to C6, and the proxy rule for the attachment stream. | New `src/linktest/stage_two_rest_c_terminals_test.go`; `deploy/Caddyfile` (the time limit of `AttachTerminal` only) | s2-rest-C-S, s2-rest-C-C, s2-rest-C-W |

### Sprint D: the stall watch and the workflow editor

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-D-K | Contract | The contract of sprint D. | `src/contracts/proto/lgtm/v1/settings.proto`; new `src/contracts/proto/lgtm/v1/workflows.proto`; `src/contracts/proto/lgtm/v1/work.proto` (comments only); the generated code; the generation list | s2-rest-B-K |
| s2-rest-D-S1 | Server | The stall watch: the settings in the sweep, the stall of a lead and of assigned work, the one wake, the replacement, the wait and the tries after a usage limit, the restarts after a crash, and the closing of an idle team, with the mock's defaults. | `src/server/internal/agents/sweep.go`, `src/server/internal/agents/workers.go` (the wait only), `src/server/internal/agents/resume.go` (the crash retries only), new `src/server/internal/agents/stall_watch.go` and `src/server/internal/agents/migrations/0015_stall_watch.sql`, `src/server/internal/teams/stall.go`, `src/server/internal/app/start.go` | s2-rest-D-K, s2-rest-B-S |
| s2-rest-D-S2 | Server | `WorkflowService`: override files in the owner's folder and in a repository's `.lgtm` folder, read and written through the service stream, with versions beside each file; blocks with roles and steps in the `Workflow` message and the Workflow part; validation, clones, saves, restores and deletion. | `src/server/internal/workflow/{library,service,workflow}.go`, new `src/server/internal/workflow/{overrides,versions}.go` and `src/server/internal/workflow/migrations/0002_workflow_overrides.sql`; `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-D-K |
| s2-rest-D-W | Website | Settings → Stall watch and Settings → Workflow on the Go server; the Workflows page on the Go server, editing phases, blocks with roles and steps, and moves, with validation, versions, restore and deletion. | `src/frontend/src/screens/service.tsx` (those two sections only), `src/frontend/src/screens/workflows.tsx`, `src/frontend/src/app.tsx` (the Workflows route only), new `src/frontend/src/server/workflows.ts`, `src/frontend/src/server/api.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/workflow-editor.spec.ts` | s2-rest-D-K, s2-rest-B-W. Browser checks wait for s2-rest-D-S1 and s2-rest-D-S2. |
| s2-rest-D-X | Stack | The paired checks D1 to D5. | New `src/linktest/stage_two_rest_d_{stall,workflows}_test.go` | s2-rest-D-S1, s2-rest-D-S2, s2-rest-D-W |

### Sprint E: notifications and the first run

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-E-K | Contract | The contract of sprint E. | New `src/contracts/proto/lgtm/v1/notifications.proto`; the generated code; the generation list | s2-rest-B-K |
| s2-rest-E-S | Server | `NotificationService`, the token of ntfy in OpenBao, the notifier on the change feed, ntfy delivery, the retry, quiet hours, the history, and the first run's mark. No email. | New `src/server/internal/notify/{service,store,notifier,ntfy,quiet,migrate}.go` and `src/server/internal/notify/migrations/0001_notifications.sql`; `src/server/internal/vault/secrets.go` (one secret name only); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-E-K, s2-rest-B-S |
| s2-rest-E-W | Website | Settings → Notifications with ntfy only and the history on the Go server, the invitation on Home, and the first run's steps Repository and First project on the Go server. | `src/frontend/src/screens/service.tsx` (`Notifications` only), `src/frontend/src/screens/home.tsx` (the invitation only), `src/frontend/src/screens/auth.tsx` (`FirstRun` only), `src/frontend/src/app.tsx` (the routes `notifications` and `setup` only), new `src/frontend/src/server/notifications.ts`, `src/frontend/src/server/api.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/notifications.spec.ts` | s2-rest-E-K, s2-rest-B-W. Browser checks wait for s2-rest-E-S. |
| s2-rest-E-X | Stack | The paired checks E1 to E5, with a stand-in ntfy server on loopback. | New `src/linktest/stage_two_rest_e_{fixture,notifications,first_run}_test.go`; new `src/linktest/testdata/carriers/` | s2-rest-E-S, s2-rest-E-W |

### Sprint F: Actions

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-F-K | Contract | The contract of sprint F. | New `src/contracts/proto/lgtm/link/v1/actions.proto` and `src/contracts/proto/lgtm/v1/actions.proto`; `src/contracts/proto/lgtm/link/v1/{commands,events,serve}.proto`; the generated code; the generation list | s2-rest-A-K |
| s2-rest-F-S | Server | `ActionService`, the triggers, the tool `run_action` with its notice, the starter of each run, the nightly full run, the queue of runs per machine, the commands and reports, the roles from a project's settings, the mark of a failed full run, the current checks for Status, and the evidence of a merge. | New `src/server/internal/actions/{service,store,queue,reports,evidence,migrate}.go` and `src/server/internal/actions/migrations/0001_actions.sql`; `src/server/internal/link/parts.go` and `src/server/internal/link/inbox.go` (the new command and report kinds only); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-F-K, s2-rest-B-S |
| s2-rest-F-C | Client | The pinned `nektos/act` runner on the host, with its fixture of what it runs; the reading of action files with `gopkg.in/yaml.v3` 3.0.1, the runner with its temporary worktree, jobs, steps, time limits and cancellation, the JUnit counts, the logs with their 7 days, and `GitDiffStat`. | New `src/client/internal/actions/{parse,run,junit,logs}.go`; `src/client/internal/link/runner_commands.go` (the two commands only); `src/client/internal/serve/dispatch.go`; `src/client/internal/checkout/git.go` (`GitDiffStat` only); `src/client/internal/link/filter.go`; `src/client/internal/app/client.go` (the sweep of old logs); `go.mod` and `go.sum` (the one module) | s2-rest-F-K, s2-rest-A-C |
| s2-rest-F-W | Website | The Actions view on the Go server with files, runs, filters, progress, logs and the mark; "Open in Files"; Settings → Workflow → Tests of a project; the checks on Status; the evidence in Git → Review merge. | `src/frontend/src/screens/workflow.tsx` (`ActionsTab`, the checks of the Overview and the tests of `WorkflowSettings` only), `src/frontend/src/screens/git.tsx` (Review merge only), `src/frontend/src/app.tsx` (the Actions tab only), new `src/frontend/src/server/actions.ts`, `src/frontend/src/server/api.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/actions.spec.ts` | s2-rest-F-K, s2-rest-A-W. Browser checks wait for s2-rest-F-S. |
| s2-rest-F-X | Stack | The paired checks F1 to F5. | New `src/linktest/stage_two_rest_f_{fixture,actions}_test.go`; new `src/linktest/testdata/actions/` | s2-rest-F-S, s2-rest-F-C, s2-rest-F-W |

### Sprint G: previews and the architecture map

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-G-K | Contract | The contract of sprint G. | New `src/contracts/proto/lgtm/link/v1/previews.proto`; `src/contracts/proto/lgtm/link/v1/{commands,events,serve}.proto`; `src/contracts/proto/lgtm/v1/{map,preview}.proto` (comments only); the generated code; the generation list | s2-rest-A-K |
| s2-rest-G-S | Server | The display listener with its ports, keys and cookies; `PreviewService` with its commands and reports; the passing of HTTP; `MapService` with its state, its build message and its frame. | New `src/server/internal/display/{listener,frames,cookies}.go`; new `src/server/internal/previews/{service,store,proxy,migrate}.go` and `src/server/internal/previews/migrations/0001_previews.sql`; new `src/server/internal/maps/{service,state}.go`; `src/server/internal/link/parts.go` and `src/server/internal/link/inbox.go` (the new kinds only); `src/server/internal/config/config.go` (`LGTM_DISPLAY_PORTS`); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-G-K, s2-rest-A-S |
| s2-rest-G-C | Client | Previews as process groups, their state and errors, their stop at a client restart, `HttpExchange` to loopback, and `StatMap`. | New `src/client/internal/previews/{run,http}.go`; `src/client/internal/checkout/files.go` (`StatMap` only); `src/client/internal/link/runner_commands.go` (the two commands only); `src/client/internal/serve/dispatch.go`; `src/client/internal/link/filter.go`; `src/client/internal/app/client.go` (the report of stopped previews at start) | s2-rest-G-K, s2-rest-A-C |
| s2-rest-G-W | Website | The Design view's Browser and Architecture pages and a project's Settings → Previews on the Go server, for projects and repositories. | `src/frontend/src/screens/browser.tsx`, `src/frontend/src/screens/map.tsx`, `src/frontend/src/screens/mocks.tsx` (the Design tab's row on the Go server only), `src/frontend/src/screens/repo.tsx` (the Design tab only), `src/frontend/src/app.tsx` (the Design tab and the Previews page only), `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/previews-map.spec.ts` | s2-rest-G-K. Browser checks wait for s2-rest-G-S. |
| s2-rest-G-X | Stack | The paired checks G1 to G4, the display ports in the stack, and a stand-in product. | New `src/linktest/stage_two_rest_g_{fixture,previews,map}_test.go`; new `src/linktest/testdata/product/`; `deploy/compose.yaml` (the display ports only); `deploy/example.env` (`LGTM_DISPLAY_PORTS` only) | s2-rest-G-S, s2-rest-G-C, s2-rest-G-W |

### Sprint H: mockups and the design file

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-H-K | Contract | The contract of sprint H. | `src/contracts/proto/lgtm/link/v1/{tools,serve}.proto`; new `src/contracts/proto/lgtm/v1/mockups.proto`; the generated code; the generation list | s2-rest-G-K |
| s2-rest-H-S | Server | The tools `record_mocks`, `record_design` and `reply_on_mockup` with the check of every path, the move to Plan of an approved design, the saves of OpenPencil, revisions and changes, `MockupService`, mockup frames at a commit, approvals with the lead's notice, feedback, the uses of the main design, the design file, and the OpenPencil frame. | New `src/server/internal/mockups/{service,store,tools,frames,design,migrate}.go` and `src/server/internal/mockups/migrations/0001_mockups.sql`; `src/server/internal/teams/tools.go` (the dispatch of the two tools only); `src/server/internal/display/frames.go` (a frame that reads at a commit, and one that passes to the editor); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-H-K, s2-rest-G-S |
| s2-rest-H-C | Client | The two tools in the tools program, `ResolveObjects` and `StatFile`. | `src/client/internal/runner/tools.go`, `src/client/internal/runner/codex_tools.go` (the two tools only); `src/client/internal/checkout/files.go`; `src/client/internal/serve/dispatch.go`; `src/client/internal/link/filter.go` | s2-rest-H-K, s2-rest-A-C |
| s2-rest-H-W | Website | Screens, revisions, changes, compare, components, data, approvals, feedback, the main design's uses, the design file with flows, components and values, and "Open in OpenPencil", on the Go server. | `src/frontend/src/screens/mocks.tsx`, `src/frontend/src/screens/design.tsx`, `src/frontend/src/screens/repo.tsx` (the Design tab only), new `src/frontend/src/server/mockups.ts`, `src/frontend/src/server/api.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/mockups.spec.ts` | s2-rest-H-K, s2-rest-G-W. Browser checks wait for s2-rest-H-S. |
| s2-rest-H-X | Stack | The paired checks H1 to H5, and OpenPencil's web editor as a service of the stack. | New `src/linktest/stage_two_rest_h_{fixture,mockups,design}_test.go`; new `src/linktest/testdata/mockups/`; `deploy/compose.yaml` (the editor service only); a new `deploy/editor.Dockerfile` from `third_party/open-pencil/Dockerfile.editor` | s2-rest-H-S, s2-rest-H-C, s2-rest-H-W |

Items that share a file are kept apart by their order.
The client's `serve/dispatch.go`, `link/filter.go` and `checkout/*.go` are edited by the client items of each sprint in the order of the sprints.
The server's `api/server.go` and `app/start.go` are edited by the server items in the order of the sprints, and D-S1 before D-S2.
The website's `server/api.ts`, `texts/en.json` and `app.tsx` are edited by the website items in the order of the sprints.
No item edits `src/mock-server/`. The sample mode keeps its own data.

### Sprint I: lines of the mock that no design owned

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-I-K | Contract | The fields of sprint I: the defaults in `ServiceSettings`, `Team.need_to_know` with its call, `ProjectSettings` with the machine for new agents and the two grants, and the recommendation, rationale, references, task and statement of a request and of the asking tools. | `src/contracts/proto/lgtm/v1/{settings,teams,projects,requests}.proto`; `src/contracts/proto/lgtm/link/v1/tools.proto`; the generated code | s2-rest-B-K |
| s2-rest-I-S | Server | The defaults, the need-to-know rule of channels, the machine for new agents, the grants and their checks in the lead's tools, and requests with recommendations, tasks and statements. | The teams, projects, requests and messages parts of `src/server/internal/`, only for these rules, and their tests | s2-rest-I-K |
| s2-rest-I-C | Client | The new arguments of the asking tools. | `src/client/internal/runner/tools.go` and `codex_tools.go` (those tools only) | s2-rest-I-K |
| s2-rest-I-W | Website | Settings → Defaults, the need-to-know switches, "Runs on", the grants, and the request card's recommendation and "Accept" on the Go server. | `src/frontend/src/screens/service.tsx`, `src/frontend/src/ui.tsx` (`BriefCard` only), `src/frontend/src/screens/messages.tsx`, `src/frontend/src/texts/en.json` | s2-rest-I-K. Browser checks wait for s2-rest-I-S. |

### Sprint J: labels on files

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-rest-J-K | Contract | The contract of sprint J. | New `src/contracts/proto/lgtm/link/v1/labels.proto`; `src/contracts/proto/lgtm/link/v1/{commands,serve,tools}.proto`; `src/contracts/proto/lgtm/v1/{checkouts,requests}.proto`; the generated code; the generation list | s2-rest-A-K, and part 12's s2-iso-contract |
| s2-rest-J-S | Server | The labels of each repository, `SetFileLabel` and `WatchFileLabels`, the command `FileLabels` after a change and after a Welcome, the refusal of "Scratch" on a tracked path, the tool `request_personal_file` as a permission request of the action "Personal file" without standing rules, and the calls of the archive. | New `src/server/internal/labels/{service,store,commands,migrate,labels_test}.go` and `src/server/internal/labels/migrations/0001_labels.sql`; `src/server/internal/checkouts/files.go` (the label and the mark of a tracked path only); the request kind only in `src/server/internal/requests/`; `src/server/internal/teams/tools.go` (the tool's dispatch only); `src/server/internal/api/server.go`; `src/server/internal/app/start.go` | s2-rest-J-K, s2-rest-A-S |
| s2-rest-J-C | Client | The stored labels, `info/exclude`, the hidden personal paths in the sandbox's plan on Linux and macOS, the copy into the attachment folder after an allowed request, the hourly archive and deletion of scratch files, and the archive calls. | New `src/client/internal/labels/{labels,exclude,archive,labels_test,archive_test}.go`; `src/client/internal/sandbox/plan.go` and `src/client/internal/sandbox/seatbelt_darwin.go` (the hidden paths only); `src/client/internal/link/runner_commands.go` (the command only); `src/client/internal/serve/dispatch.go`; `src/client/internal/runner/tools.go` (the tool only); `src/client/internal/link/filter.go`; `src/client/internal/app/client.go` (the hourly sweep) | s2-rest-J-K, s2-rest-A-C, and part 12's s2-iso-client-launch |
| s2-rest-J-W | Website | Setting and removing a label in Files, the labels in the tree, the mark of a labelled tracked path, the request "Personal file" in every place that shows requests, and the archive with "Restore". | `src/frontend/src/screens/files.tsx`, `src/frontend/src/thread.tsx` and `src/frontend/src/screens/questions.tsx` (the new request action only), `src/frontend/src/server/checkouts.ts`, `src/frontend/src/texts/en.json`, a new `src/frontend/e2e/file-labels.spec.ts` | s2-rest-J-K, s2-rest-A-W. Browser checks wait for s2-rest-J-S. |
| s2-rest-J-X | Stack | The paired checks J1 to J3. | New `src/linktest/stage_two_rest_j_labels_test.go` | s2-rest-J-S, s2-rest-J-C, s2-rest-J-W |

## Paired checks

The paired checks run the real server and the real client against a real PostgreSQL database, with the stand-in harness, as in stage 1.
The browser parts run in the loopback namespace of the browser suite.

| Check | Outcome | What is observed |
|---|---|---|
| A1 | Files reads any checkout | A project with a lead and one worker lists three checkouts. A folder lists folders first, with Git marks. A search finds a file by part of its name. A text file opens in the editor, a PNG picture shows as a picture, an SVG file and a ZIP file show their size and a download, and a 3 MiB download arrives whole with the same SHA-256. |
| A2 | Files saves and commits | The owner edits a file of the lead's worktree and saves it. The file on disk has the new text and its mode. The lead's thread holds the notice of the change. The stand-in changes the file, and the next save is refused with "The file changed since you opened it." Commit in Files makes a commit of that one path with the owner's message. The owner creates a file and a folder, renames the file into the folder, and deletes the folder. The lead's thread holds a notice of each change. A creation at an existing path is refused with "The path already exists.", and a deletion of a folder whose number of entries changed is refused. The main checkout refuses all three. |
| A3 | Git shows a checkout | Status shows the branch, the machine, the agent, 2 ahead and 1 behind the merge target, staged and unstaged changes with line counts, and a rename. A diff draws in unified and split view. A 3 MiB change is marked large. History lists 30 commits, then the next 30, and a commit opens with its files and a diff. |
| A4 | Git changes a checkout | Stage, unstage and discard of one file and of all work. Discard leaves an untracked file in place. A commit of the staged changes runs no hook of the repository. The same request key sent twice makes one commit. |
| A5 | Update, integrate and conflicts | Update from base merges the merge target. Integrate lists the blocker of a working team lead, then merges the team's branch when it is idle. A conflicting update shows the conflicted file in parts. One choice per block writes the result, the file is staged, and Continue commits. A second conflict is aborted, and the worktree is as before. |
| A6 | Paths never leave a checkout | A path with `..`, a symbolic link to a folder outside, and a path under `.git` are each refused. A folder or an agent that the client does not know is refused. The main checkout refuses a save and a commit with "The main checkout is read-only here." |
| A7 | An offline machine | The client stops. Files and Git keep the last listing and say that the machine is not connected. The client starts, and the view works again. |
| A8 | The service stream survives what it should | A server restart and a dropped stream each end the calls in flight with `unavailable`, and the client opens a new service stream after the next Welcome. A 65th open call is refused with "The machine is busy." |
| B1 | Service settings take effect | The public address appears in a new machine token. With "Me" and a connected stand-in GitHub account, the next commit of a new worker carries that account, and a push reaches a stand-in remote with that account's token from `GetPushToken`; with "The bot", the bot's name and token are used. With removal of credits on, a project's merge message has no `Co-Authored-By:` line. Two pages that save on the same revision: the second is refused. |
| B2 | About and restart | About shows the version, the data folder, the database, the vault, the machines and the licence. The update check says that no release source is set, and with a stand-in source, that a newer version exists. Restart ends the server with status 75. The stack starts it again, and a working lead goes on. |
| B3 | A project changes | A new name shows everywhere, and the branch is the same. A new goal reaches the lead as a notice. An archived project is restored. A deleted archived project leaves every list, and a deletion of an active project is refused. |
| B4 | A project's workflow settings | A project with agent review off and 2 full rounds: the next sprint's copy has both. An earlier sprint keeps its copy. A new project has automatic merge of fix sprints and the nightly full run on. A fix sprint moved to Done under `fix_users_cannot_see` after a passing full run merges into the project's branch without the owner, and a merge into the base branch still waits for the owner. |
| B5 | A machine’s agent limit | The owner sets the limit to 1. The machine shows 1, the client receives it in its state, and a second worker's start is refused as a full machine. The first agent keeps running. Clearing the limit returns the machine's own. |
| B6 | A generated commit message | With the stand-in as the model for Git messages, "Generate" fills one line from the staged patch. A model that the machine does not offer is refused with its sentence. |
| C1 | A real shell | With terminals on, the owner opens a terminal in a project. The prompt shows. `printf`, `cd`, `git status` and a full-screen program work. Control and C stops `sleep 100`. With terminals off, an open is refused, and turning them off closes the open one. |
| C2 | Sessions | The owner opens three terminals in different checkouts, renames one, switches between them and closes one. A ninth on the machine is refused. |
| C3 | Reattach and take over | A reload shows the same shell and its recent output. A second browser attaches read-only, and its keys are refused until "Take over". A server restart, a dropped stream and a client restart keep the shell, and both pages reattach. A shell without a page ends after 5 minutes under a controlled clock. |
| C4 | Nothing of a terminal is stored | After C1 to C3, no table of the database and no log line of the server or the client holds a byte that was typed or shown. |
| C5 | Paste from a message | An agent's message holds a shell block. "Paste in terminal" opens the project's terminal and puts the command at the prompt without running it. |
| C6 | An agent's session | The stand-in runs a command through `terminal/create`. The panel lists the agent's session, the owner's page watches its output, and its keys are not sent. "Take over agent session" interrupts the command, the stand-in's tool call ends as interrupted, and the owner's keys reach the shell. |
| D1 | Stall settings take effect | A new server shows the mock's values. With a worker time of 1 minute under a controlled clock, the silent worker gets one wake, and its lead hears of it 10 minutes later. A silent project lead puts an entry on the bell. An assigned task that its holder has not started reaches the lead after 5 minutes. With stall watch off, none of them happens. |
| D2 | Nudge, replacement, waiting and retries | The second stall in a row with replacement at 2 stops the worker and queues its task. An agent stopped by a usage limit is tried again after the wait, and stops after the last try with the failure on the bell. A harness process that dies is resumed once with one restart, and not a second time. An idle team is stopped after its time, and its branch stays. |
| D3 | Clone and edit a workflow | The owner clones the shipped build loop as a repository's override, which becomes a file of its `.lgtm` folder, adds a phase with a block, a role and steps, a move with a gate, and changes a setting. A move to a missing phase shows its problem before a save. The repository's next sprint keeps the new copy, and an older sprint keeps its own. |
| D4 | Versions | Two pages edit version 1. The first save makes version 2, and the second is refused. Restoring version 1 makes version 3 with version 1's content. After 21 saves, 20 versions are kept beside the file. |
| D5 | Delete and order | Deleting the repository's override file makes its projects use the owner's override, and deleting that one the shipped workflow. Settings → Workflow chooses the owner's folder, shows the order, and sets the defaults of the owner's override. |
| E1 | ntfy | The owner sets a stand-in ntfy server with a token. The test arrives with the token. The page shows only that a token is set. A question of an agent arrives with its title and link. |
| E2 | Only ntfy | Settings → Notifications on the Go server shows ntfy and no email section. An approval arrives at the stand-in ntfy server with its link. A token that the stand-in refuses shows the refusal as the reason. |
| E3 | Events and quiet hours | A sprint that is done sends nothing while its event is off. A question in quiet hours is held and sent at their end. An agent failure in quiet hours with the bypass is sent at once. |
| E4 | History and retries | A stand-in that refuses once makes a delivery that the automatic retry sends. A stand-in that refuses twice leaves it failed with its reason, and the owner's retry sends it. The history opens the question's page and marks all read. The invitation on Home disappears after ntfy is on. |
| E5 | The first run | A fresh server opens the first run after the sign-in. The owner enters a folder, sees its branch and remote, writes a goal and chooses the model. The project starts, and the first run does not open again. |
| F1 | Actions list and open | The repository's four action files list with their triggers, jobs and steps. "Open in Files" opens the file. |
| F2 | A run progresses and ends | The owner runs the check. It runs on the lead's head commit in a temporary worktree, which is gone afterwards. Each step's state and log grow while it runs. The run ends passed with the counts of its JUnit report, its commit, branch and times. |
| F3 | Failures, refusals and cancellation | A failing test gives a failed run with its failures. A file with a matrix runs each of its jobs. A job with `services` is refused at its start, naming the key. A push through LGTM Studio starts the action whose trigger names the branch, and an agent's `run_action` starts a run that names the agent, and the agent hears its outcome. A second run on the machine waits as queued. Cancel stops a running step's process group. A client that never takes the run gives an errored run. |
| F4 | Past runs, the mark and Status | Runs filter by action. A failed full run on the project's branch marks the view, and a passed one clears it. Status shows the newest check and full run. |
| F5 | The evidence of a merge | A merge that waits for the owner shows the full run on its head, the newest review's verdict and grade, and the size of the change. |
| G1 | Previews are kept | The owner adds a preview with a name, a command, a port and a machine, changes its command, and removes another. A duplicate name is refused. |
| G2 | A preview runs and shows | Start runs the stand-in product. The preview goes from starting to running. The frame shows the product's page and its scripts and styles by absolute paths, reloads, and opens in a new tab. Stop ends the process group. A product that exits shows failed with its output. A client restart reports it stopped. |
| G3 | A frame stays apart | A request to a display port without the key or its cookie gets 404. The website's session cookie never reaches the product. A response that sets a cookie of that name is refused. A WebSocket upgrade without an origin gets 501. |
| G4 | The map | "Draw" sends the lead the message, and the map shows "being built". The stand-in writes `floorplan/index.html` and `graph.json` and ends its turn. The map shows with its build time and counts, in a frame. A symbolic link in place of the page is refused. |
| H1 | Mockups are recorded | The stand-in designer commits two screens and records them. The Design view shows both with revision 1 and their thumbnails. A second record changes one file, and that screen shows changed, revision 2, and an unseen change. A record with a missing path is refused. |
| H2 | Mockups are read and compared | A screen opens at phone and desktop size with its states. Compare shows revision 1 beside revision 2. Marking the change seen clears it. Components and data fields list with their uses and matches. |
| H3 | Approval and feedback | Feedback on a screen reaches its designer as the owner's message, and the designer's `reply_on_mockup` shows under the comment. The owner approves a screen, then the whole design; the project moves to Plan, and the lead receives the notice. The orchestrator decided on 2026-12-02, by recommendation, that the project-scoped Plan phase is not built now, and the owner may change this. The shipped build loop keeps Plan as a sprint phase, so the approved design leaves the project in Design, and the check skips the move to Plan. |
| H4 | The repository's design | The repository agent's record lists flows, components and values. Its screens list the projects that change them. "Create the design file" sends the agent the message. The file's path and last change show. |
| H5 | OpenPencil | "Open in OpenPencil" opens the stack's editor in a frame with the repository's design file. A save there writes the file into the repository agent's checkout, and the agent hears of it. |
| J1 | A personal file stays hidden | The owner labels `notes/private.md` "Personal". A worker started afterwards reads it with its harness and with `cat`, and each read fails with "No such file or directory". It calls `request_personal_file`, the request shows on the website, and "Allow once" returns the path of a copy that the worker reads. "Deny" returns a refusal. A file that the owner attaches to a message reaches the worker. |
| J2 | A scratch file stays out of Git and ages out | The owner labels `scratch/` "Scratch". A file the worker writes there does not appear in `git status` of any worktree of the repository. Labelling a tracked file "Scratch" is refused with "The file is in Git." Under a controlled clock, the file moves to the archive after 7 days and is deleted after 30. "Restore" brings an archived file back to its path. |
| J3 | Labels reach every checkout | A label set in the lead's worktree shows in a worker's worktree and in the main checkout. A second machine of the repository receives the same labels after its next Welcome. |
| R | All of it, for real | On the everyday stack with the real harnesses, the owner edits and commits in Files, merges in Git, works in a terminal from a phone, runs this repository's check action, previews the website, and builds the map. This is the owner's own check. |

## What the owner asked for, and what this design adds

### What the owner asked for

- The order of 2026-12-01: the rest of the website, with the kept lines and the terminals.
- The decisions on Files, Git, terminals, notifications, Actions, the Design view, the map and the versions of a workflow, listed under "Decisions".

### What this design adds to meet them

- The service stream, because the folder operations wait up to 25 seconds and the link's messages hold 64 KiB, and a terminal, a file and a product's page need neither.
- The display ports, because a page made by an agent or a product must never share the website's origin.
- The tools `record_mocks` and `record_design`, because the Go server knows nothing of mockups unless an agent tells it.
- The notices to an agent whose worktree the owner changed.

### Additions for the owner's yes

These are not in the work items.
On 2026-12-02 the owner answered this list. Creating, renaming and deleting files became rules of Files (sprint A), and labels on files became sprint J. The server does not take pictures of mockups.

- Later, by the owner's answer of 2026-12-02: more of GitHub's Actions tab than the mock shows, such as pages of runs, stop and rerun, turning an action off, and a run summary (issue 1615). It waits for a comparison of what is missing that does not make the view a copy of GitHub's.
- Later, by the owner's answer of 2026-12-02: secrets of a run other than `GITHUB_TOKEN`, which will be kept in OpenBao, and jobs that need containers or services.
- A frame on a host name of its own instead of a port of its own.
- Later, by the owner's answer of 2026-12-02: notification carriers other than ntfy, email among them.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **A service stream beside the link** carries reads, writes, terminals and pages. Detail.
2. **The main checkout is read-only** in Files and Git. Mock: "Read-only" and "Agents never edit the base branch directly" of `screens/files.tsx`.
3. **Files is a small editor that creates, renames and deletes.** Owner, 2026-12-02. The mock offers Save, Commit, Download and Copy path, and the builder adds the three actions and lists them.
4. **Discard never deletes an untracked file.** Detail.
5. **Git runs no hook** for the owner's commits, updates and integrations. Detail.
6. **A generated commit message is not counted on Usage.** Detail.
7. **Terminals** are off until the owner turns on "Project terminal", live 5 minutes after the last page leaves, and outlive a restart of the client. Mock: `service.remote.project_terminal` and the terminal texts of `live/terminal.tsx` and `screens/terminal.tsx`. Detail: at most 8 per machine.
8. **"Read-only" includes an agent's own session.** Mock: "Watch agent session" and "Take over agent session".
9. **Terminal input travels in short calls** gathered for 10 milliseconds. Detail.
10. **Pushes and pull requests appear as the bot or the owner.** Mock: "Pushes and pull requests appear as" in Connections, and "On GitHub, appear as" in Project Settings.
11. **Removing agent credits** is off by default and changes no commit already made. Mock: `removeCredits: false` of the mock's settings. Detail: the merge messages and Claude Code's own credit setting.
12. **About shows the data folder.** Mock: "Data folder" of About.
13. **The update check reads `LGTM_RELEASE_URL`.** Detail.
14. **A restart is an exit with status 75.** Detail.
15. **Deleting a project hides it for good** and removes nothing on a machine. Mock: the deletion text of Project Settings.
16. **Fix sprints that users cannot see merge on their own,** on for a new project, never into the base branch. Mock: "Fix sprints merge on their own" with `autoMergeFix: true`.
17. **Workflow overrides are files** in the owner's folder and in a repository's `.lgtm` folder. Mock: "Your overrides", "A .lgtm folder in a repository wins over your overrides", and `workflowPath`.
18. **The editor edits phases, blocks with roles and steps, and moves.** Mock: the editor of `screens/workflows.tsx`.
19. **The last 20 versions** of an override are kept. Detail.
20. **Stall watch values** are the mock's: assigned work 5 minutes, worker 10, lead 20, one wake first, replacement after 3 stalls, a wait of 5 minutes after a usage limit with 12 tries, 1 restart after a crash, and an idle team closed after 60 minutes. Mock: the Stall watch section of Settings.
21. **Notifications held in quiet hours** are sent at their end when their work is still open. Mock: "Open alerts are sent when quiet hours end." Detail: oldest first.
22. **A failed delivery is retried once by itself,** after 1 minute, and "Retry" sends it again. Detail.
23. **Email is not built.** Owner, 2026-12-02: notifications use only ntfy for now, although the mock shows an email section.
24. **Actions run as their files say,** by the owner's Run, an agent's tool, or a trigger. Mock: the runs started by agents and by LGTM Studio, the nightly full run, and the action files of `actions-data.ts`. Detail: the pinned `nektos/act` on the host, one run at a time on a machine.
25. **Test counts come from JUnit reports.** Detail.
26. **Logs stay on the machine for 7 days.** Detail.
27. **A frame gets a port of its own.** Detail.
28. **Previews run a command.** Mock: the preview's command, port and machine in `screens/browser.tsx`.
29. **WebSocket upgrades pass through authorized preview frames.** Revised on 2026-12-24.
30. **The map is built by an agent** with Floorplan. Mock: "An agent is reading the code" of `screens/map.tsx`.
31. **Mockups and the design file are described by agents** through tools. Detail.
32. **Thumbnails are frames drawn small.** Mock: the small `Frame` of `screens/mocks.tsx`. Owner, 2026-12-02: no pictures are taken on the server.
33. **Comments carry the agents' replies.** Mock: the designer's replies under a comment in `screens/mocks.tsx`.
34. **Approving the whole design moves the project to Plan.** Mock: "Design approved. The project moved to Plan."
35. **A new design file is made by the repository agent.** Detail.
36. **OpenPencil edits, and a save reaches the checkout.** Mock: "Edit design".
37. **The sample mode and the mock server do not change.** Detail.
38. **New sentences follow the owner's rule of 2026-11-30.** Detail: the builder keeps the mock's words, writes new sentences as labels and outcomes only, and lists them in its result for the owner to read afterwards. The expected new sentences are "The machine is not connected.", "The machine did not answer in time.", "The machine is busy.", "The path is not valid.", "The main checkout is read-only here.", "The file changed since you opened it.", "The file is larger than 64 MiB.", "The owner changed {path}.", "The checkout has uncommitted changes.", "The agent of this checkout is working.", "The team cannot be integrated yet.", "The conflict changed.", "The settings changed since you opened them.", "The model for Git messages is not available on this machine.", "The owner changed the goal: {goal}", "Terminals are turned off in Settings.", "Another page holds this terminal.", "You have written nothing for {time}. Say what you are doing.", "The workflow is not valid.", "The workflow changed since you opened it.", "Build the codebase map with Floorplan in your checkout, or bring it up to date.", "A path of the mockups is not in the commit.", "The owner approved the design.", "Feedback on {screen} (comment {id}): {text}", "Create the repository's design file with OpenPencil, commit it, and record it with record_design.", "The owner created {path}.", "The owner renamed {old_path} to {path}.", "The owner deleted {path}.", "The path already exists.", "The folder changed since you opened it." and "The file is in Git."
39. **Labels on files** are "Personal" and "Scratch", kept on the server for each repository. A new "Personal" label reaches a running agent at its next start, and a label does not reach Git's history. Archived scratch files stay on their machine. Owner, 2026-12-02, for the labels; detail, for the rest.
