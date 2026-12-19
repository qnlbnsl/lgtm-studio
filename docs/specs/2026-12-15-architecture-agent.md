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

A link between two repositories is computed when the view is read. A web request that one repository leaves unanswered meets an endpoint of another repository by the same rule that joins requests inside one checkout. Such a link is always inferred, because no scan observed it. Nothing of one repository is written into the graph of another. A correction stays with its repository, and a card of the view opens the board of its own repository.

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
