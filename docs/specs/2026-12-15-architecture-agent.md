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

### When an agent is offered the map tools

The restriction to leads and builders and the consent come from this specification of 2026-12-18. The parity work decided on 2026-12-19 that the offer of the tools also follows the consent (issue 2447).

An agent's start lists the three tools only when a call would be answered at that moment. The agent must be a lead, a team lead or a builder. Its project must be a work project that is neither archived nor deleted, so the repository agent and the builders it starts in the repository's own project never list them. The consent of the repository must be on. One function of the Agents part, `MapToolsAtStart`, makes this decision for a new lead, an import lead, a new worker and a resume. It asks the Architecture part for the consent, so the Agents part reads none of the Architecture part's tables.

A change of the consent reaches an agent when it next starts or resumes. A running session keeps the list of tools it started with. Each call is checked again against the current state, by `MapToolRepository` in the Agents part and by `MapLookup` in the Architecture part. So after the consent is turned off, a running agent still lists the tools, but each of its calls is refused with the sentence that the owner has not shared the map. After the consent is turned on, an agent that is already running gets the tools at its next start or resume.

This behaviour is the same in Personal and in Connect, because the server decides the offer and checks each call.

The tools answer only from the newest saved graph. They never read a running job's provisional graph or the graph that a question of the dedicated agent is about. They cannot read source, list files, start or refresh an analysis, or change the map. Each answer names the graph, its commit, how complete its analysis is, and whether the checkout has changed since. A map that is not a complete analysis asks the agent to verify a missing result against the source.

The tools behave the same in Personal and in Connect. The server answers from the saved graph, so a lookup works while the client that holds the checkout is offline.

## Several repositories viewed together

This section is a proposal of the Floorplan parity work of 2026-12-18. It is not an owner decision.

Floorplan draws several repositories as one map from one analysis. That conflicts with two rules of Studio. Each repository has its own analysis, its own graph and its own cache of unchanged files. The consent that lets the leads and the builders of a repository read its map belongs to that repository.

The proposal keeps both rules. A person chooses, under View with… on the Architecture page, other repositories to view together with the repository of the page. Nothing is combined by default. The server reads the newest saved graph of each chosen repository and shows its system view as one group. A repository without a saved graph is named as missing, and no analysis starts for it.

A link between two repositories is computed when the view is read. A web request that one repository leaves unanswered meets an endpoint of another repository by the same rule that joins requests inside one checkout. A remote procedure call meets a handler of another repository only when both name the same full procedure, such as `/shop.v1.OrderService/PlaceOrder`, and only one other repository handles it. The saved scan names the full procedure of a call in two cases. The call reached, by an exact match, a procedure that a copy of the contract in its own checkout declares and that no code of the checkout handles. Or the call is a web request sent by hand to the path of a procedure. A call that the scan knows only by its method name stays unlinked, because a method name alone does not name its service (issue 2415). Such a link is always inferred, because no scan observed it. Nothing of one repository is written into the graph of another. A correction stays with its repository, and a card of the view opens the board of its own repository.

Since 2026-12-18, the view draws on the canvas of the board, so a person pans, zooms and reads an arrow as on the board of one repository. The overview holds one card for each repository and an arrow between two repositories wherever a call of one meets what the other answers. Opening a repository shows its group: its own system view inside its frame, with the cards of the other repositories that it calls and that call it. The panel of an arrow lists each call with its place in the calling repository and the reason of the link.

Since 2026-12-19, a search in the toolbar of the combined view asks the newest saved graph of each chosen repository, and of no other, with the search of one repository. The website joins the answers into one list of at most 40 hits, ranked by one rule, and every hit names its repository. A hit opens the board of its repository at the item. A board opened from the combined view keeps the chosen repositories and the open group in its address, in the keys `combined` and `cgroup`, and its toolbar offers the way back to the same combined view. A reload, a copied address and the browser's back and forward return to the same place. The search needs no new procedure of the server, and it starts no analysis.

Since the parity work of 2026-12-19, the overview holds one card for each deployable part of each repository, such as a website, an interface for programs and a worker. A deployable part is an area of the kind interface, service or worker, or an area of no kind whose files run in one process. Every part names its repository, so two parts of the same name in two repositories stay two cards. A repository without deployable parts is one card, and a chosen repository without a saved graph is one card that says so. The server names the part at each end of a link between two repositories, in `from_part` and `to_part` of `ArchitectureSystemLink`. The part is the card of the call or of the endpoint when that card is deployable, or else the one deployable part that runs in the process of the call or of the endpoint. A request answered in a shared folder of a backend therefore lands on the interface that serves the route, and not on the worker. A process that two parts share names no part, and the end falls back to the card of its whole repository. The arrows between the parts of one repository come from its own system view. A part opens the board of its repository at that part, and the panel of a part offers the group of its repository. The selected card and the place of the canvas, once the person moved it, are kept in the address, in the keys `sel` and `view`.

Beside the parts of a repository with deployable parts stand its shared libraries, its stores and its external services, as its saved system view classifies them. The shared libraries are its top-level areas of the kind library, and several of them are one card, Shared libraries, which opens the group of the repository. The stores and the external services are the stores, the hosts and the marked packages that its system view uses. A store or an external service is drawn when a part or a shared library of its repository reaches it. A host that several chosen repositories call is one card only when the identifier of the external holds the same host, and that card names every repository that calls it, with an arrow from each. Two cards that only share a label stay two cards, each named with its repository. A saved map records no connection target of a store, so no safe common identity of a database is recorded, and the parity work of 2026-12-19 keeps the stores of two repositories apart. Nothing reads a connection string, an environment file or a secret to find one, and no two stores are joined by the name of a table. A shared card goes with the last chosen repository that calls it.

The parity work of 2026-12-19 lets the dedicated agent of a repository mark a package as an outside service, as the author of a Floorplan map picks the meaningful packages. The agent sends, with `architecture_describe`, a description whose item is the identifier of a package that the scan of its repository recorded, such as `x:npm:<name>`, with the plain name of the service and one sentence on what the product uses it for. The server refuses a package that the scan of that repository did not record, also one that only another repository's scan recorded. The server also refuses a name that holds a path, something that looks like a key, a token or a password, or code. The mark is saved with the descriptions of that repository's own analysis, so nothing is stored across repositories. The card of a marked package carries `service`, its label is the name of the mark, and it stands with the hosts among the outside cards of the system view. No name of a package makes it a service: there is no list of known libraries and no matching of words, so an unmarked package stays off the overview, and so do programs. On the overview, two repositories share the card of a marked package only when they marked the same package with the same name. Two packages with the same mark, and one package with two marks, stay apart. The mark behaves the same in Personal and in Connect, because the agent runs on the client that holds the checkout and the server saves the mark.

The parity work of 2026-12-19 adds flows and a tour across the chosen repositories. The website composes them when the view is read, only from the chosen repositories that hold a saved graph, and stores nothing. A flow of one repository is continued by a flow of another only across a call of a link of the server: the first flow ends in the file that makes the call, and the second starts at the endpoint that the call reaches. Two flows are never joined by their names. The list of flows has one group for each repository and one group of the flows that cross. A crossing flow plays in the combined view as its tour, every step names its repository, and a step opens on the board of its own repository. The step of the tour is kept in the address, in the keys `xflow` and `xstep`. A repository that the person removes from the view takes its steps and its crossing flows with it at once. No question to an agent spans repositories, and nothing widens an agent's access. A board opened from the combined view keeps the selection, the place of the canvas and the step of the tour in the keys `csel`, `cview`, `cxflow` and `cxstep`, so the way back returns to the same place.

The view is for a person and only reads. The map tools of agents never reach it. A lookup still resolves the repository from the caller's own project and answers from that repository's saved graph alone.

The view behaves the same in every deployment mode. In single node local mode, which Personal promises, every repository is on the one client of the computer. In multi node local mode, single node remote mode and multi node remote mode, which Connect covers, the repositories may live on different clients. The server composes the view from the saved graphs that it already holds, so a client that is offline does not stop the view.

## Blueprints planned before the code exists

This section is a proposal from the Floorplan parity work of 2026-12-18. It is not an owner decision, and the owner can change any part of it.

A blueprint is a map that the dedicated agent plans from a specification before the code exists. A blueprint starts only when a person asks for one on the Architecture page. The person pastes the specification, or names a file of the checkout. The website reads that file and sends its text, so the agent reads the specification and nothing else. The agent gets no checkout folder, no extra permission and no automatic approval. Its only tool is `architecture_submit_plan`, and in a blueprint job that tool checks the plan for structure and refuses any path. The chosen checkout only names the client whose agent plans.

A blueprint belongs to one repository, and the server keeps it apart from the scanned graphs. A blueprint never replaces a scanned graph, never mixes into one, and never changes the reuse of a scan by its commit. A blueprint never counts as the repository's code map. The map tools of other agents, the corrections, the descriptions, the questions and the import's check for a mapped repository all read only scanned graphs. When a scanned map exists, the scanned map is the default view, and the blueprint stays readable as planned. Every card of a blueprint is dashed and carries a Planned badge.

A change request plans a new version from the newest one. The server keeps the ten newest versions, and Undo goes back one version.

The "Build this" button copies a request for an agent about one planned part, and it launches nothing. Floorplan 0.11.0 behaves the same way: it shows the request for a part and copies it, so this is parity and not a gap. Creating a task from a planned part is out of scope.

The copied request is plain text with a bounded length. It names the part, its planned responsibility, the parts that hold it, and its planned dependencies in both directions, which are the parts that it uses and the parts that use it. It lists the planned parts inside it. It lists the findings and the open questions of the design review that are about the part or a part inside it, and a stale review is labelled as stale with the version that it read. It ends with an instruction to check that the prerequisites exist before the work starts. Each list holds at most twelve lines, the findings at most ten, and each line at most three hundred characters. A blueprint holds no file, so the request holds no path, no file content and no secret.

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

## Which files and routes get a description

The owner decided on 2026-12-26 that an agent describes only the important files and routes of a map, and that it describes them with care. This replaces the brief of 2026-12-18, by which every file and route needed a description. In the first real map of this repository, one agent had to describe 2,768 items, and about 84 percent of its texts came from a generator.

Every other item shows the leading comment of its code when the scan found one. Without such a comment, it shows nothing beyond its real name. The map never shows a sentence that nobody wrote for the item.

The server chooses the important items from facts of the scan (`graph/importance.go`):

- A repository with at most 300 files of product code and routes needs a description for all of them.
- A larger repository needs at most 300 descriptions.
- The first items are the files where a program, a server or a screen starts.
- The next items are the files that answer requests, the files whose definitions at least five other files use, and the routes that at least five places call.
- Every area gets at least five items, so that no area stays without an explanation.
- Migrations, fixtures, mocks, examples, scripts and code that does not ship come last.
- The variants of a contract message never need a description, because the comments of the contract explain them.

The server refuses a description that is a fill-in text (`graph/wording.go`). It takes the words of the item out of each text and compares what stays over the whole map. A number stays unless it belongs to the name of the item, because a period or a limit carries meaning. A sentence of which most words also stand in the sentences of at least six other items is refused. The check holds no list of phrases, so it does not depend on the agent that wrote them. The refusal tells the agent to read the source or to leave the item out. A name that many items share refuses nothing. The description is saved, and the agent is asked for a better name.

An agent leaves an item out when it sends the item without a name and a sentence. No agent is asked for that item again until its content changes or the person retries. An empty entry never removes a description that counts. The map stays complete while the agents left out at most one in ten of the important items. A map with fewer than ten important items therefore needs all of them. Above that, the map is partial and says how many items have no description.

A description that an earlier job saved and that is a fill-in text neither shows nor counts. The next job asks for it again and says why. The server saves the refusal with the text, so the text stays refused until another one replaces it.

The server records which version of these rules judged a map. When it starts, it judges every saved map of an earlier version again. A map that was complete can then become partial, and the person can retry it. A map that lost its scan cannot be judged again, and it keeps its earlier result.

While a job runs, its agents read the source from the checkout that the job scanned. For an import, this is the worktree of the import. After the job, the dedicated agent reads the folder of the repository.

### Several agents describe a large map

After the boundaries are accepted, the server splits the missing descriptions into shares when they are more than one batch of 40. A share holds the items of one area, or of a few small areas, and at most 60 items. At most four agents describe at the same time, and each has one share. They use the harness, the account, the model, the effort and the read-only tools of the Architecture agent. An agent can describe only the items of its own share, and it cannot write a plan or a note.

The dedicated Architecture agent stays the one that the person talks to. It waits while the shares are open, and it then writes the notes of the changed cards. A map that lacks at most 40 descriptions, such as after most refreshes, is described by the dedicated agent alone.

The server stores every share, so a restart continues with the same agents.

- An agent that fails, is stopped or makes no progress gives its share back, and another agent gets it. A share gets three agents at most.
- An account without usage left or without a sign-in ends the shares that wait, because no other agent of the account can answer. This holds for the end of a turn, for an agent that fails at its start, and for a start that the server refuses.
- A machine that already runs its most agents costs no attempt. The share waits while another describing agent of the job runs. When none runs, the dedicated agent describes the rest by itself.
- An agent that was told to stop counts against the four until its end is confirmed. This also holds for the agents of an earlier job.
- A machine that the person removed ends the job. The map is partial, and it names the removed machine as the reason.
- A client that is offline keeps its agents and its shares until the time for the descriptions is over.
- A share that no agent finished makes the map partial, and the job says how many shares were not finished and why.
- A cancel stops all agents of the job.

The job counts the usage of all its agents. The conversations of the describing agents do not appear in the list of the Architecture page.

The rules are the same in every deployment mode. In SNLM the agents run on the local client. In MNLM, MNRM and SNRM they run on the client that holds the checkout, and the server keeps the shares. The server stores them on PostgreSQL and on SQLite in the same way.

## Recent work traced through the commits of tasks

This section records the Floorplan parity work of 2026-12-18 and 2026-12-19. Its rules are the choices of that work, and its last paragraph is a proposal.

The recent changes of a graph say which task of a team made each change, when the records prove it. A scan lists the commits that lead from the commit of the graph before it to its own commit, newest first and without merges. Each listed commit names its object name and the paths that it touched. The newest 100 listed commits also name the lines that they changed in each file, as the file stands after the commit, at most 200 files of a commit and 64 spans of a file. The client reads these lines from the hunk headers of Git's diff without context, reads past the changed lines without keeping them, and stops reading after 32 mebibytes (MiB). A deleted file, a binary file and a path that Git must quote have no line evidence. The scan reads no message and no author. The server names the commit of the newest graph when it starts a scan, so a first analysis lists no commits.

The server reads the finished tasks of the repository's teams from the Board part, with the commits that their finishes recorded. Architecture only reads those tables. A task belongs to the repository through its sprint, so a task of another repository never appears. A review task is left out, because its finish names the commit of the task that it reviewed. The newest listed commit that touched a changed file decides its task, and a file whose newest commit no task recorded stays without a task. Nothing is linked by a title or by a time. A change that no task explains stays under Other changes, such as an uncommitted file or a file of a commit that no task recorded.

A route counts as changed through a task only with evidence of its lines. The route's handler must be a definition of the changed file with its first and last line, and the commit that decides the file's task must have changed a line inside that span. A route without such evidence is never marked, also when its file changed. A file that also differs from its commit has no line evidence that fits it, so its routes are not marked. A changed route is listed after its file, by its method and address, and its own card carries the change mark and the task. Its file already counts on the cards around it, so the route adds nothing to their counts.

Each task names its label and title, what the person asked for and what was done. What was done is the first sentence of the task's last summary. Both are cleaned like every other sentence of the page, and the dedicated agent writes neither.

What the person asked for stays empty unless the records hold the person's own words, and the sprint goal, which the lead wrote, never stands for it. The one record that holds such words today is the brief of a task that the person added on the Board. Its first sentence is the request. A task that a lead planned has no request, and the page then shows no line for it. The Board keeps no words of the person for a team or a sprint. A request that the person made only in a chat stays out, because the board reads no chats (issue 2427).

Each changed card gets its own distinct note, as the recent work of Floorplan 0.11.0 has. A note is one or two plain sentences on how the card relates to what the task asked for: what changed on it and why the task needed it. The candidates for a note are the files that changed through a task of this repository and were not deleted, and the routes that changed through a task. A test, a generated file, a lock file and a private file are no candidates. At most 40 candidates of one graph are listed, the cards of the newest tasks first. The agent chooses among them the files and routes whose behaviour changed for the task, usually 3 to 15, and skips tests and drive-by edits. An area that holds changed cards shows their count and names their newest task. It carries a note only when the agent writes one for it.

The dedicated agent writes the notes during the analysis or refresh that found the changes, with `architecture_describe`, in its field `notes`. The answer of that tool lists the candidates without a note, with each task's label, title and record of what was done, the task's commits that touched the card's file, and the other paths of those commits. The agent reads the changed source with `architecture_read_source`, with its usual limits and masking. The server checks each note. It refuses a note on a card that is no candidate and no area with changed cards, a note on a test, and a note beyond the fifteenth of the graph. It also refuses a note that another card carries, one that copies the sprint goal or the task's title, summary or request, one longer than 300 bytes or two sentences, and one that names a file, folder or address outside its card, a secret or a line of source. The server cleans each accepted note like every other sentence and stores it for that graph. A card without an accepted note shows none, and no other sentence takes its place.

The notes never decide whether a map is complete, because they explain history and not the code. Once every important file and route has a description, the job asks for notes until three cards carry one, or every candidate when fewer changed, at most twice. A turn that ends without a new note ends the job at once, and an agent that never sends notes, such as one with an older tool, ends it after those rounds. The job then ends complete, and its warning says how many notes the cards carry and how many the job asked for. An import's analysis never waits for notes. A refresh without the agent writes no notes, so its cards show none, and the map still counts as complete.

The exported page and the JSON export carry the notes only when the person chooses Recent work. Each note passes the same rule as a sentence of a task, so a note that names a path of the computer or holds code is left out. Without Recent work, neither file names a task or a note, and the JSON export leaves out the changed routes, because only a task's commit says that a route changed.

The Recent changes list groups the changed files and routes under their tasks and shows the note of each under its path or route. Its Recent work board shows the changed cards together on one focused board, and each card there shows its own note in place of its summary. The Highlight changes switch hides the marks of changed cards and the notes. The address keeps the board and the switch.

The recent work behaves the same in every deployment mode. In single node local mode (SNLM), the local client lists the commits and the local server reads the tasks. The agent that writes the notes runs on the client of the chosen checkout in every mode, and the server checks and stores the notes. In multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM), the client of the chosen checkout lists the commits, and the server reads the tasks of all teams. The grouping is computed from the saved scan, so a graph stays readable with its recent work while that client is offline. A refresh on another checkout of the same repository can lack the commit of the graph before it, and then its changes stay under Other changes.

A squash merge or a rebase replaces the commits that a task recorded, so its files stay under Other changes (issue 2425). The proposal is that the merge of a team's branch records its merge commit beside the tasks that it carries. That changes the Board part, so it waits for the owner.

## A design review answers on a blueprint

This section is a proposal from the Floorplan parity work of 2026-12-18. It is not an owner decision, and the owner can change any part of it.

A design review is a check of the newest version of a blueprint by the dedicated agent. A review starts only when a person asks for one on the Architecture page, with the button Review beside the version of the blueprint. The person chooses the client and the account of the agent, as for a blueprint. The request names the version that the person sees, and the server refuses it when the blueprint has a newer version by then.

The agent of a review reads two things: the plan of that version and the specification that the version was planned from. The server puts both in the agent's first message. The agent gets no checkout folder, no extra permission and no automatic approval, because the checkout may not exist yet. Its only tool in a review is `architecture_submit_review`. The server answers every other tool of the dedicated agent with a refusal while the review runs, so the agent cannot look up a scan or read a source file.

The agent answers with a short summary and at most 40 findings. Each finding has one of five kinds:

- A missing part is a responsibility that the specification needs and that no planned part holds.
- An unclear responsibility is a planned part whose summary is vague, or that overlaps another part.
- A risky dependency is a planned link, or a missing one, that couples two parts too tightly, makes one part a single point of failure, or reverses the direction of a call.
- A gap against the specification is a requirement of the specification that the blueprint does not meet.
- An open question is a choice about a planned part that the specification leaves open and that must be settled before the part is built.

Every finding names the planned part that it is about, by the identifier of an area of that version. A missing part names the planned part that would hold it or call it. A risky dependency also names the planned part on the other end. The server checks each finding against the areas of that version, and it refuses a finding that names no planned part, in the same way that it checks a blueprint. The server saves with each finding the planned parts that enclose the parts it names. The agent has four attempts. A review with no findings is allowed, because a sound blueprint has nothing to report.

The server saves the accepted review with the identifier and the number of the version that it reviewed. The review is kept apart from the scanned graphs and from the versions of the blueprint. The map tools of other agents, the corrections, the descriptions, the questions and the import never read a review, as they never read a blueprint. The server keeps the ten newest reviews of a repository.

The board shows a current review on the planned cards. A card with findings carries a count, its detail panel lists the findings about that part, and a panel under the version of the blueprint lists the summary and every finding. A finding opens the part that it names. A finding about a part inside another part also counts on the card of each enclosing part, so a finding about a nested part shows on the system view. The detail panel of the enclosing part names the nested part as a link that opens it.

A review is stale when the blueprint has another newest version than the one that the review read. A change of the blueprint makes the review stale, and the page says which version the review read and which version the blueprint has now. A stale review stays readable in its panel, but its findings no longer mark the cards, because the parts may have changed. Undo back to the reviewed version makes the review current again. When the newest version has a review of its own, the page shows that review.

A review runs as the one job of the repository, like an analysis and a blueprint. While another job runs, the server refuses a review. While a review runs, a new analysis or blueprint returns the running job and starts nothing, and Undo is refused. A cancelled or failed review saves nothing. A review works with every harness that the dedicated agent supports, such as Claude and Codex, through the same agent path as a blueprint.

A review behaves the same in Personal and in Connect. In single node local mode (SNLM), the local client runs the agent and the local server saves the review. In multi node local mode (MNLM), single node remote mode (SNRM) and multi node remote mode (MNRM), the client of the chosen checkout runs the agent and the server saves the review. A saved review stays readable while that client is offline, and a new review needs the client online.

## Deployment and verification

In Personal mode the local client scans and the local server saves the graph. In Connect mode the selected remote client scans its own checkout. The server owns job state and graph history across browser reloads and client disconnects. Both modes work with any eligible Studio harness. No standalone Claude installation or external map service is required.

Demonstrate this in the Studio repository and a small unrelated fixture. Show the system view, a flow crossing a process boundary, evidence, a follow-up question, cached reopening and a refresh after an edit. Verify that imports, unrelated pages, and unopened tabs start zero analysis jobs. Exercise cancellation, failure, offline viewing, large inputs, and separation between repositories. Include automated checks and a visual walkthrough. Record unverified cases explicitly.
