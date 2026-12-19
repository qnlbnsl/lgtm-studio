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

## Deployment and verification

In Personal mode the local client scans and the local server saves the graph. In Connect mode the selected remote client scans its own checkout. The server owns job state and graph history across browser reloads and client disconnects. Both modes work with any eligible Studio harness. No standalone Claude installation or external map service is required.

Demonstrate this in the Studio repository and a small unrelated fixture. Show the system view, a flow crossing a process boundary, evidence, a follow-up question, cached reopening and a refresh after an edit. Verify that imports, unrelated pages, and unopened tabs start zero analysis jobs. Exercise cancellation, failure, offline viewing, large inputs, and separation between repositories. Include automated checks and a visual walkthrough. Record unverified cases explicitly.
