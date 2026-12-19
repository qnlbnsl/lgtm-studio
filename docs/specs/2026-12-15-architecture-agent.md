# Architecture opens on demand

Decision on 2026-12-15. A person opens Architecture to understand how a repository works. The first useful view explains its main responsibilities and how they connect. It must answer a concrete question such as “What happens after I approve an import?” by walking a highlighted path from the screen to the client, server state, and reply.

## Ownership and cost

Build Architecture into Studio. Keep the tab boundary narrow enough for future component plugins to contribute a tab at a known location. A general plugin mechanism is future work.

Architecture owns a dedicated agent, conversation, and analysis scripts. The import agent and the project lead never create or refresh the map. A repository that never opens the tab must spend no time building one. Opening the tab checks for a saved graph first. Explain the cost of first analysis and offer a deliberate start. Let the user choose the account and client, see progress and costs, cancel, retry, and return to the same job. Reopening the tab must never launch duplicate work. A cached graph remains readable during refresh or while its client is offline. A stale graph shows the revision it describes and what needs updating.

## What the map explains

Study the installed Floorplan reference, including the scanner, planner, descriptions, graph builder, viewer, graph queries and refresh path. Implement an original native Studio experience. Preserve attribution in NOTICE and follow the repository rules for third-party material.

1. Run bounded analysis scripts on the client holding the chosen checkout. Identify active entry points, symbols, file dependencies, endpoints, calls between processes, stores, queues and external services. Distinguish shipped code from generated files, experiments, legacy packages, and documentation. Explain gaps in coverage. Never execute arbitrary repository scripts during discovery.
2. Give a dedicated harness-neutral agent evidence to choose meaningful, nested boundaries and explain them in plain language. Verify its structured output against the scan. Keep observed connections distinct from inferred ones. Include evidence with paths, lines and revision where possible. Report unmapped files, unresolved edges and invalid references.
3. Store a versioned graph scoped to repository and revision. Reuse unchanged analyses. Keep secrets, private configuration, and unrelated checkout data out of the graph. Preserve user corrections. Support incremental refresh and export.
4. Show an arranged canvas with readable cards, directional links, pan, zoom, fit, search, filters, keyboard controls, breadcrumbs, responsive details and focus mode. Drill from system to subsystem to files, symbols and endpoints. Make evidence open the right source location. Show meaningful entry points first.
5. Add a guided tour and step-by-step flows through screens, requests and persistence. A question about an area or connection opens the dedicated Architecture chat and highlights the answer on the graph. Keep the user’s place. Include screens, recent changes and actionable health findings. Bound large diagrams by progressive disclosure.

## Other agents read the saved map

Decision on 2026-12-18, from the Floorplan parity work. The owner can let the leads and the builders of a repository's teams read its map. The consent belongs to the repository, and it is off until the owner turns it on in the Export menu of the Architecture page. Turning it off stops the next lookup.

A lead, an import lead, a team lead and a builder get three read-only tools: `map_find`, `map_show` and `map_path`. A test writer, a reviewer, a chat and the dedicated Architecture agent do not get them. The server resolves the repository from the caller's own project, never from the request.

The tools answer only from the newest saved graph. They never read a running job's provisional graph or the graph that a question of the dedicated agent is about. They cannot read source, list files, start or refresh an analysis, or change the map. Each answer names the graph, its commit, how complete its analysis is, and whether the checkout has changed since. A map that is not a complete analysis asks the agent to verify a missing result against the source.

The tools behave the same in Personal and in Connect. The server answers from the saved graph, so a lookup works while the client that holds the checkout is offline.

## Several repositories viewed together

This section is a proposal of the Floorplan parity work of 2026-12-18. It is not an owner decision.

Floorplan draws several repositories as one map from one analysis. That conflicts with two rules of Studio. Each repository has its own analysis, its own graph and its own cache of unchanged files. The consent that lets the leads and the builders of a repository read its map belongs to that repository.

The proposal keeps both rules. A person chooses, under View with… on the Architecture page, other repositories to view together with the repository of the page. Nothing is combined by default. The server reads the newest saved graph of each chosen repository and shows its system view as one group. A repository without a saved graph is named as missing, and no analysis starts for it.

A link between two repositories is computed when the view is read. A web request that one repository leaves unanswered meets an endpoint of another repository by the same rule that joins requests inside one checkout. A remote procedure call meets a handler of another repository only when both name the same full procedure, such as `/shop.v1.OrderService/PlaceOrder`, and only one other repository handles it. The saved scan names the full procedure of a call in two cases. The call reached, by an exact match, a procedure that a copy of the contract in its own checkout declares and that no code of the checkout handles. Or the call is a web request sent by hand to the path of a procedure. A call that the scan knows only by its method name stays unlinked, because a method name alone does not name its service (issue 2415). Such a link is always inferred, because no scan observed it. Nothing of one repository is written into the graph of another. A correction stays with its repository, and a card of the view opens the board of its own repository.

Since 2026-12-18, the view draws on the canvas of the board, so a person pans, zooms and reads an arrow as on the board of one repository. The overview holds one card for each repository and an arrow between two repositories wherever a call of one meets what the other answers. Opening a repository shows its group: its own system view inside its frame, with the cards of the other repositories that it calls and that call it. The panel of an arrow lists each call with its place in the calling repository and the reason of the link.

The view is for a person and only reads. The map tools of agents never reach it. A lookup still resolves the repository from the caller's own project and answers from that repository's saved graph alone.

The view behaves the same in every deployment mode. In single node local mode, which Personal promises, every repository is on the one client of the computer. In multi node local mode, single node remote mode and multi node remote mode, which Connect covers, the repositories may live on different clients. The server composes the view from the saved graphs that it already holds, so a client that is offline does not stop the view.

## Blueprints planned before the code exists

This section is a proposal from the Floorplan parity work of 2026-12-18. It is not an owner decision, and the owner can change any part of it.

A blueprint is a map that the dedicated agent plans from a specification before the code exists. A blueprint starts only when a person asks for one on the Architecture page. The person pastes the specification, or names a file of the checkout. The website reads that file and sends its text, so the agent reads the specification and nothing else. The agent gets no checkout folder, no extra permission and no automatic approval. Its only tool is `architecture_submit_plan`, and in a blueprint job that tool checks the plan for structure and refuses any path. The chosen checkout only names the client whose agent plans.

A blueprint belongs to one repository, and the server keeps it apart from the scanned graphs. A blueprint never replaces a scanned graph, never mixes into one, and never changes the reuse of a scan by its commit. A blueprint never counts as the repository's code map. The map tools of other agents, the corrections, the descriptions, the questions and the import's check for a mapped repository all read only scanned graphs. When a scanned map exists, the scanned map is the default view, and the blueprint stays readable as planned. Every card of a blueprint is dashed and carries a Planned badge.

A change request plans a new version from the newest one. The server keeps the ten newest versions, and Undo goes back one version.

The "Build this" button copies a request that names a planned part, its planned responsibility and its planned neighbours. It creates no task and no team. Building the part as a task of an agent would cross into the teams and the tasks, which needs an owner decision first.

A blueprint behaves the same in Personal and in Connect, and in all four topologies of [the deployment modes](../modes.md). In single node local mode (SNLM), the local client runs the agent and the local server keeps the versions. In multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM), the client of the chosen checkout runs the agent and the server keeps the versions. A blueprint stays readable while that client is offline, and a new version needs the client online.

## Questions while the client of the checkout is offline

This section records what the Floorplan parity work built on 2026-12-18, and a proposal of the same date. The proposal is not an owner decision.

### What is built: a refusal that names the client

The dedicated agent runs on the client that holds the checkout of the selected graph. The server grants `architecture_read_source` only to that client, because only that client holds the source. So an offline client cannot answer a question, and no other client answers in its place.

A question while that client is offline is refused with one sentence that names the client by its current name, such as "The client Workbench is offline, so the Architecture agent cannot answer." A client without a name is called the client that holds the checkout. The refusal is a statement and holds no instruction. The server calls no client, so no source is read. No conversation starts, stops or receives the question, and the question stays in the field of the page. The saved graph stays readable, and a repository whose client is online is not affected. The refusal is written in `offlineQuestion` in `src/server/internal/architecture/ask.go`.

The refusal is the same in every deployment mode. In single node local mode (SNLM), which Personal promises, the client and the server share one computer, so the client is offline only when its program is stopped. In multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM), which Connect covers, the client of the checkout can be offline while the server and the page run.

### Proposal: an answer from the saved graph alone on another client

Another online client could run the dedicated agent with the saved graph only. The agent would be the same global chat with the Architecture tool set, read-only and without a folder of any checkout. Its tools would read the saved graph through `architecture_overview`, `architecture_find`, `architecture_show`, `architecture_path` and `architecture_files`. The server would refuse `architecture_read_source`, `architecture_submit_plan` and `architecture_describe` in that conversation. The server, and not the agent, would add one statement to every answer of that conversation: "The source was not read, because the client Workbench is offline. This answer comes from the saved graph alone." Because the server writes that statement, no answer can leave it out.

The proposal keeps the rules of Studio as follows:

- **One analysis per repository.** A question starts no analysis, and the conversation cannot submit a plan or descriptions, so the graph does not change.
- **Per-repository consent.** The dedicated agent never gets the map tools `map_find`, `map_show` and `map_path`, so the consent of the repository is not involved and does not change.
- **Masking.** The tools read only the saved graph, which already holds no private file, no secret and no line of source. No file is read on either client.

The proposal is not built, because it needs decisions of the owner:

- A repository has one live conversation, and a start on another client ends the conversation on the offline client. The person would lose the context of that conversation, and it is open which conversation continues when the client of the checkout returns.
- The person would choose the other client and an account on it. That client may run agents of other teams, and its account would pay for the answer.
- The sandbox of a global chat has no folder of a checkout. A check on Linux and on macOS that the harness on the other client reads no file of a checkout that this client holds is still missing.

The proposal would differ by deployment mode. In SNLM, the one client is the client of the checkout, so no other client exists, and the question stays refused. In MNLM and MNRM, another client may be online, and the proposal would apply there. In SNRM, the person has one client, so the question stays refused, as in SNLM.

## Recent work traced through the commits of tasks

This section records the Floorplan parity work of 2026-12-18. Its last paragraph is a proposal, and it is not an owner decision.

The recent changes of a graph say which task of a team made each change, when the records prove it. A scan lists the commits that lead from the commit of the graph before it to its own commit, newest first and without merges. Each listed commit names only its object name and the paths that it touched. The scan reads no message, no author and no file content. The server names the commit of the newest graph when it starts a scan, so a first analysis lists no commits.

The server reads the finished tasks of the repository's teams from the Board part, with the commits that their finishes recorded. Architecture only reads those tables. A task belongs to the repository through its sprint, so a task of another repository never appears. A review task is left out, because its finish names the commit of the task that it reviewed. The newest listed commit that touched a changed file decides its task, and a file whose newest commit no task recorded stays without a task. Nothing is linked by a title or by a time. A change that no task explains stays under Other changes, such as an uncommitted file or a file of a commit that no task recorded.

Each task names its label and title, what was asked for and what was done. What was asked for is the first sentence of the goal of the task's sprint. What was done is the first sentence of the task's last summary. Both are cleaned like every other sentence of the page. The dedicated agent writes none of them. Each card carries the note of the newest task that changed a file inside it.

The Recent changes list groups the changed files under their tasks. Its Recent work board shows the changed files together on one focused board, and each card there shows its note in place of its summary. The Highlight changes switch hides the marks of changed cards and the notes. The address keeps the board and the switch.

The recent work behaves the same in every deployment mode. In single node local mode (SNLM), the local client lists the commits and the local server reads the tasks. In multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM), the client of the chosen checkout lists the commits, and the server reads the tasks of all teams. The grouping is computed from the saved scan, so a graph stays readable with its recent work while that client is offline. A refresh on another checkout of the same repository can lack the commit of the graph before it, and then its changes stay under Other changes.

A squash merge or a rebase replaces the commits that a task recorded, so its files stay under Other changes (issue 2425). The proposal is that the merge of a team's branch records its merge commit beside the tasks that it carries. That changes the Board part, so it waits for the owner.

## Deployment and verification

In Personal mode the local client scans and the local server saves the graph. In Connect mode the selected remote client scans its own checkout. The server owns job state and graph history across browser reloads and client disconnects. Both modes work with any eligible Studio harness. No standalone Claude installation or external map service is required.

Demonstrate this in the Studio repository and a small unrelated fixture. Show the system view, a flow crossing a process boundary, evidence, a follow-up question, cached reopening and a refresh after an edit. Verify that imports, unrelated pages, and unopened tabs start zero analysis jobs. Exercise cancellation, failure, offline viewing, large inputs, and separation between repositories. Include automated checks and a visual walkthrough. Record unverified cases explicitly.
