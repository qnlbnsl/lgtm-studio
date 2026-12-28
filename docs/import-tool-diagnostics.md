# How Studio reports a blocked import

On 2026-12-19, the import audit traced the path from the agent's tool list to the server and back.
The initial scan of revision `91452b8e6` found 2,125 candidate lines in 238 files.
The count includes references, repeated branches and internal errors.
The table groups the sites by the place where Studio decides what the caller sees.
The checks cover the import paths in both Personal and Connect.
A passing check does not prove that every third-party harness can run every tool.

## How to identify the failing layer

| Where the problem starts | What should reach the caller | What checks the boundary |
| --- | --- | --- |
| The tool reader in `src/runner/internal/agents/tools.go` receives a malformed or oversized message. | The reader reports a protocol error. | The runner checks the input limit before decoding a call. |
| The role list or tool socket denies the call. | The session lacks the tool. The agent can send the missing capability to its lead. | `TestToolCatalogMatchesTheAgentActions` compares the tool catalog with the actions of an agent. `TestRecordingToolsRelayOverRunnerSocket` checks the live socket. |
| The outgoing filter rejects an argument or cannot refresh its secrets. | The runner says that the call never left the machine. | `TestToolFieldsSurviveScreening` exercises the request fields. `TestCallToolScreensStyleAttributes` checks safe and sensitive attributes. |
| The link rejects a request, loses a reply or exceeds a limit. | The caller sees a safe category. A lost response can mean that the action already happened. | `TestToolDiagnosticsDoNotEchoTransportText` and `TestKeeperToolRefusalKeepsItsMeaning` cover the relay and the keeper. |
| A server handler returns a domain refusal. | The caller gets its specific reason. An unexpected internal failure gets a generic message without the private error. | The server classifies the error in `src/server/internal/link/unary.go`. The runner converts the transport code in `src/runner/internal/agents/tools_socket.go`. |
| A model or worker assignment cannot start. | The lead sees the model rejection reason or an invalid reviewer assignment. | `TestWorkerDiagnosticsCoverEveryRejection` checks the model reasons. |
| The import preview lacks permission, an assignment or a usable checkout. | The caller learns which prerequisite failed. Checking a failed launch returns the startup diagnostic. Only an explicit retry restarts that launch. | `TestManagedImportPreview` and `TestImportTeamBrowserAccess` use the preview service. |
| The managed browser is busy, unavailable or missing. | Capacity pressure allows a later attempt. An outage waits for a working browser. A missing service or repeated failure pauses review with a reason. | `TestImportWorkersAndCompleteness` exercises recovery. The browser tests exercise delayed rendering and interaction. |
| A test request would reuse a previous baseline. | The caller gets the old run identifier and a warning that no new tests ran. | `TestImportBaselineIsPrivateAndPinned` checks this response. |

## When Studio should wake an agent

- A direct import lead can continue after a successful turn without a parent agent.
- A review holds its team through verification and collection.
- A named screen review includes the source commit, the assigned inventory and the linked records.
- A whole inventory check still covers the whole revision.
- An approval wakes the waiting requester for that workflow revision or test proposal.
- A legacy import test proposal continues through its import lead.
- A failed direct message notifies the sender.
- A failed notification cannot create a chain of new notifications.
- A board acknowledgement closes a requested reply. A later message that requires a response must request one.

## What remains a separate decision

A test run still needs the appropriate test settings.
A managed preview still respects the owner's preparation choice.
A private browser tab still requires its own permission outside an import.
A worker can commit locally in its assigned worktree.
The lead coordinates shared checkout changes and delivery.
