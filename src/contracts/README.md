# The contract between the website, the server and the runner

This folder holds the contract of LGTM Studio, written in Protocol Buffers.
The owner decided on 2026-11-23 to split the product into a website, a server and a client.
The owner decided on 2026-12-21 to call the machine program the runner, and to use client for the website and the desktop only.
The three parts meet only here, so that one part can be rewritten without the others.
The owner chose Protocol Buffers and gRPC, a protocol for remote procedure calls, on 2026-11-12.

### How a lead recovers a checkout

On 2026-12-19, Studio added `repair_checkout` for project and team leads in Personal and Connect modes.
Omit `worker_id` for the lead's own worktree.
The server checks the current assignment on every call.
Only a writable lead can request its own worktree or a direct worker's worktree on the same machine.
The runner receives the saved repository, worktree and branch in `CheckoutRecovery`.
It returns only the outcome to the agent.
A successful call with `repaired` set to false means the registration already worked.
Recovery never starts a worker turn.

A resume can carry the same assignment in `StartAgent.checkout_recovery`.
The runner can restore a missing Git registration when the repository roots, worktree pointer, branch ownership and files all check out.
It keeps working files intact.
The agent can retry the interrupted operation once the checkout is ready.

### How a verified import reaches GitHub

On 2026-12-18, Studio added the GitHub destination to the import invitation in Personal and Connect modes.
The website returns the repository name and the selected base only when the owner starts the full import.
The server binds delivery to that repository, the original base commit and the verified tip.
The `verified_import` field in `PushBranch` carries this binding.
The ordinary source branch stays empty so an older runner refuses the operation.
A new runner checks the branch and its history before publishing.
The server waits for GitHub to confirm the merge and leaves the original working folder unchanged.

## What is here

- `proto/lgtm/v1/` holds the website's messages and calls.
- `proto/lgtm/link/v1/` holds the messages and calls between a server and a runner.
- [The voice protocol](voice.md) in `proto/lgtm/voice/v1/` defines the messages between Studio and a voice add-on.
- `proto/lgtm/keeper/v1/` holds the frames between a runner and the keeper of one agent.
- `gen/lgtm/` holds the generated JavaScript and TypeScript declarations. `gen/go/` holds the generated Go messages and Connect services. Commit the generated files and make changes in the Protocol Buffers source.
- `testdata/` holds the contract descriptions and worked examples of a join token and the signed proofs.
- `buf.yaml` and `buf.gen.yaml` set up the tool `buf`.

### The website contract in `lgtm.v1`

| File | Service | What it covers |
|---|---|---|
| `session.proto` | `SessionService` | What answers at an address, signing in and signing out |
| `runners.proto` | `RunnerService` | The runners of a server, and the tokens that let a runner join |
| `common.proto` | | The shape of a `Watch` reply and its position in the change feed |
| `browser.proto` | `BrowserService` | Sharing one desktop browser tab with a running agent |
| `chats.proto` | `ChatService` | Independent conversations, repository summaries and requests to turn a chat into a project |
| `projects.proto` | `ProjectService` | Watching saved repositories, inspecting a folder, scanning named folders for repositories, listing a folder's child folders, and adding a repository or attaching a folder |
| `architecture.proto` | `ArchitectureService` | The Architecture page of a repository: the estimate, the analysis job and its progress, the saved graphs, their boards, items, connections, search, paths, corrections, questions to the dedicated agent, and the exports |
| `preview.proto` | `PreviewService` | The running product of a project, or of a repository's main checkout: its previews, a request to start or stop one, a short-lived address of its page, and a request to add, change or remove a preview |
| `requests.proto` | `RequestService` | The requests that agents wait on, their answers, standing rules, and the permission settings |
| `work.proto` | `WorkService` | The board of a project: sprints, tasks, posts, the workflow, teams, the end result and reviews |
| `usage.proto` | `UsageService` | The limits of each harness account, the recorded tokens with estimated prices, and usage findings |
| `connections.proto` | `ConnectionService` | Connected GitHub accounts, the person's GitHub sign-in through the device flow, and a search of their repositories |
| `streams.proto` | `StreamService` | One shared stream that carries several watches of a page, so that a page on HTTP/1.1 keeps connections free for its other calls |
| `signins.proto` | `SignInService` | The sign-ins of each harness that the server holds, their attempts on a machine, and the methods each harness offers |
| `agents.proto` | `AgentService` | The agents and their threads, the choices of each harness on a machine, and the actions of the owner on an agent |
| `addons.proto` | `AddonService`, `HomeService` | The add-ons of a server, the callers of their tools, and the command centers of Home |
| `browser_forward.proto` | `BrowserForwardService` | A page of a development server that the desktop browser reads through the runner of an agent |
| `diagnostics.proto` | `DiagnosticsService` | The private diagnostics that a signed-in session records |
| `model_defaults.proto` | | The records of the shared model policy, which `SettingsService` reads and saves |
| `voice_call.proto` | | The frames of a voice call between a signed-in page and the server |
| `attachments.proto` | `AttachmentService` | The pictures and files that the owner attaches to a message |
| `checkouts.proto` | `FileService`, `GitService` | The files and the Git state of the checkouts of a project or a repository, and the labels of files |
| `settings.proto` | `SettingsService` | The settings and the status of the service |
| `terminals.proto` | `TerminalService` | The terminals that the owner opens on a machine |
| `workflows.proto` | `WorkflowService` | Agent profiles and workflows with their versions, and the runs of projects |
| `notifications.proto` | `NotificationService` | The settings of notifications, their carrier, and the list of notifications |
| `actions.proto` | `ActionService` | The action files of a checkout, their runs, and what the owner sees before a merge |
| `mockups.proto` | `MockupService` | The mockups that a lead recorded and the design file of a repository |
| `design_room.proto` | `DesignRoomService` | The live drawing that agents and people edit together: a join with its stream of bytes, and the frames inside that stream |
| `agent_files.proto` | `AgentFilesService` | The levels of the files that each agent starts with, their history, and the approvals of a repository file |
| `harness_settings.proto` | `HarnessSettingsService` | The defaults of each harness, the models of each kind of work, installation, and the import of the owner's own settings |
| `tests.proto` | `TestService` | The test runs that runners carry out, and the test settings of a repository |

A browser cannot speak gRPC itself. The website uses the Connect protocol over `fetch`.
A server that answers Connect can answer gRPC from the same files.

The website contract is at revision 4. A server lists what it answers in
`GetServerResponse.services`, and the interface offers only that. Entries are case-sensitive, fully
qualified Protocol Buffers service names without slashes or method suffixes. The interface ignores
unknown entries. Revision 3 ended the sample server and its `sample` field.

### The server and runner contract in `lgtm.link.v1`

| File | Service | What it covers |
|---|---|---|
| `link.proto` | `LinkService` | Joining and opening the stream, including the proof of both ends, and the calls beside the stream for start instructions, tools, sign-ins, attachments, push tokens, start files, start secrets, test sources and session backups |
| `commands.proto` | | Commands the server sends, machine standing, and the results the runner sends back |
| `events.proto` | | Ordered reports from the runner, their acknowledgements, and heartbeats |
| `folders.proto` | | Folder inspection and scanning, child folder listing, empty repository creation, cloning, merging, pushing and the machine's signing key, with facts or fixed refusals |
| `agents.proto` | | Agent and harness commands, held-start inventory, steering, and ordered output and cleanup reports |
| `tools.proto` | | The requests, results and refusals of LGTM Studio's tools for an agent, carried by `CallTool` |
| `requests.proto` | | The requests that an agent waits on, their answers, and a change of an agent's level |
| `usage.proto` | | The limits of an account as a session observed them, and the token counts of a turn |
| `signins.proto` | | The sign-in attempts on a machine, and the sign-ins that the calls `GetSignIn` and `PutSignIn` carry |
| `serve.proto` | | The calls that the server makes on a machine through the stream `Serve` |
| `actions.proto` | | The runs of action files on a machine and their reports |
| `previews.proto` | | The previews that a machine runs and their reports |
| `labels.proto` | | The labels of the files of a repository that a machine applies |
| `tests.proto` | | The test tools of a machine, the parts of a test run, and the test sources of `HasTestSource`, `PutTestSource` and `GetTestSource` |
| `architecture.proto` | | The bounded scan of a checkout for the Architecture page, carried by `MachineCall`, and the tools of the dedicated Architecture agent, carried by `CallTool` |

### The keeper protocol in `lgtm.keeper.v1`

The keeper is a process of the runner program that holds one agent's session and outlives the
runner process. `keeper.proto` defines the frames that the two speak over a Unix socket. The
protocol has a version of its own, which is 1. Its first frames, the version in their field 1,
and the frame `EndNow` keep their numbers in every version.

## Rules

- A change to what a part sends or reads starts in a `.proto` file. Run `pnpm --filter @lgtm/api generate` after it. Generation needs Go 1.26 or newer.
- `pnpm --filter @lgtm/api check` lints the files, regenerates the contract, and runs the Go contract tests. It fails on changed or untracked files in `gen/`.
- A field number is never used again, and a field's type never changes. Add a new field instead.
- A change that breaks an older website raises the `contract` number that `GetServer` returns. The interface and the server each name the revision they speak.
- On 2026-12-09, `CreatePostRequest` gained the repeated `continuations` field at number 9 for the recipient bindings shown by the agent watch. The website contract stayed at revision 1. An older website may omit the field and still store a post. A governed recipient requires its exact binding before the post can wake it. A missing binding retains the post and records the refused wake. The link source did not change, so its frozen revision and hashes stay the same. These rules apply in every deployment mode.
- Calls in `lgtm.v1` need a website session, except `SessionService.GetServer` and `SessionService.SignIn`. The session travels in a cookie that the server sets. No message carries it.
- The shared `Watch` shape in `common.proto` starts with `all`, then sends a `saved` record or a `removed_id` for each change. The first `position` is the highest position the records include, or zero when no change is visible. Each later `position` is higher. `WatchPreviews` follows this shape. The contract has no call `WatchMap`. `ArchitectureService` offers `WatchArchitecture`.
- `LinkService.Join` needs a join token, and `LinkService.Open` needs the machine's key. Both operate outside the website session.
- The link `lgtm.link.v1` is frozen at revision 12. A change to any source in `proto/lgtm/link/v1/` needs the next revision and a new entry in `testdata/link-frozen.json`.
- On 2027-01-01, revision 10 added a read-only import planning call in every mode. The runner resolves observed occurrences against component sources. The server can track the assignment and verify the returned bytes without interpreting placement decisions.
- On 2027-01-01, revision 11 bound a reviewer’s saved preview observations to the candidate in every mode. The runner checks coverage before it accepts an approval.
- On 2027-01-01, the unshipped revision 12 also added `submit_import_review` in every mode. The runner validates the structured verdict through the read-only `CheckImportAnswer` call before Studio records it for the assigned reviewer. This uses the frozen assignment even when the lead is paused or has no open checkout.
- On 2027-01-01, revision 12 added findings and proposed changes for each independent assignment in every mode. On unchanged work, the runner keeps every finding open unless the owner explicitly overrides that finding.
  The website records the finding, the reason and the time.
  The runner receives the decision for the named assignment and candidate.
  Agents have no tool to override a finding.
- The contract between the server and the runner defines link revision 12. Both peers require an exact match. The calls beside the stream, such as `GetStartInstructions` and `CallTool`, present the current stream's connection token in the `Lgtm-Link-Token` header.
- On 2026-12-21, link revision 5 retired the lead tool for proposing a model assignment. Both message directions reserve field 45. The owner sets work assignments through Models. Website revision 2 removes the model row editor and requires the selected workflow digest for manual action runs. Personal and self-hosted installations use the same contracts.
- The frozen link source hashes include comments. Keep every previous revision line byte for byte at its original line number. The comma belongs on the new revision's line, before the object. Set `LGTM_LINK_BASE` to the previous reviewed commit during review. Advance the baseline to the newly landed revision after review.
- On 2026-11-28, the owner approved a one-time exception to amend revision 2 in place. Review the three changed source hashes against the previous reviewed commit and require the revision 1 line to keep its bytes and position. Run the gate with `LGTM_LINK_BASE` set to the exact reviewed amendment commit. Update the shared base in `link-base.txt` when the amendment lands.
- For revision 3, set `LGTM_LINK_BASE` to the full Git commit identifier of amended revision 2 in every checkout that checks the candidate. Check that the amended commit is an ancestor of the candidate and that the record adds exactly one line. Run the gate again against the same base on the exact landed commit. Move the shared baseline to the full revision 3 commit only after the reviewed freeze lands and that check passes. Rerun the gate with the new baseline.
- For revision 4, set `LGTM_LINK_BASE` to the full Git commit identifier of the landed revision 3 freeze in every checkout that checks the candidate. Check that the record adds exactly one line and keeps the lines of revisions 1 to 3 byte for byte. Run the gate again against the same base on the exact landed commit. Move the shared baseline to the full revision 4 commit only after the reviewed freeze lands and that check passes.
- On 2026-12-01, stage 1 amended revision 4 in place, because nothing has shipped. It added `requests.proto` and `usage.proto` and changed the revision 4 line of the record. Run the gate with `LGTM_LINK_BASE` set to the full commit of the landed revision 3 freeze, which keeps the lines of revisions 1 to 3 byte for byte.
- On 2026-12-02, issue 1821 amended revision 4 in place again with the same base. `FolderFacts` gained `current_commit`, the commit that a checkout's HEAD names.
- On 2026-12-02, issues 1884 and 1885 amended revision 4 in place again with the same base. The comments of `FolderFacts.remote` and `FolderFacts.main_branch` changed and no field changed. The runner sends the Secure Shell shorthand `user@host:owner/repo.git` as `ssh://host/owner/repo.git`, and it asks the remote for its default branch when a checkout has no `refs/remotes/origin/HEAD`.
- On 2026-12-02, stage 2 amended revision 4 in place again with the same base. It added `actions.proto`, `labels.proto`, `previews.proto`, `serve.proto`, `signins.proto` and `tests.proto`, ten calls of `LinkService`, and new arms, fields and values in the other files. The keeper protocol stays at version 1, because it only gained fields and arms.
- On 2026-12-02, sprint I of stage 2, part 9, amended revision 4 in place again with the same base. `tools.proto` gained the tool `ask_owner`, its messages, the enum `LeadGrantKind` and two refusal kinds.
- On 2026-12-02, sprint H of stage 2, part 9, amended revision 4 in place again with the same base. `tools.proto` gained the tool `reply_on_mockup`, its messages, the refusal kind `UNKNOWN_MOCK_COMMENT`, `RecordMocksRequest.design_file` and `MockComponentRecord.screen_ids`. `serve.proto` gained `WriteFile.design_file`.
- On 2026-12-04, the interactive run mode slice amended revision 4 in place again with the same base. `Harness` gained `interactive`, `StartAgent` gained `run_mode`, `terminal_id` and `writer_fence`, and `agents.proto` gained the enums `AgentRunMode` and `AgentTerminalState` and the report `AgentTerminalReport`, which `Event` carries as `agent_terminal`. The comment of `AttachTerminal` in `serve.proto` changed. The keeper protocol is unchanged.
- On 2026-12-04, issue 1904 amended revision 4 in place again with the same base. `WorkerState` gained `WORKER_STATE_WAITING`, `WorkerSummary` and `ReadWorkerResult` gained `wait`, and `tools.proto` gained the message `WorkerWait` and the enums `WorkerWaitKind` and `WorkerWaitAnswerer`.
- On 2026-12-04, the later parts of issue 1904 amended revision 4 in place again with the same base. `tools.proto` gained the lead's tool `answer_worker` with `AnswerWorkerRequest` and `AnswerWorkerResult`, three refusal kinds, `WorkerWait.request_id`, and `requests` on `WorkerSummary` and `ReadWorkerResult`.
- On 2026-12-04, review round 1 of issue 1904 amended revision 4 in place again with the same base. `PermissionAsked` in `requests.proto` gained `subject_cut`, which marks a command, host or tool name that is not whole, apart from `cut`, which marks shortened display text. The public `lgtm.v1.PermissionAsked` gained the same field. `WorkerSummary` and `ReadWorkerResult` in `tools.proto` lost `wait`, whose request is the first of `requests`, and gained `requests_left_out`, which counts the open requests that a reply leaves out to stay within the Link's bound.
- On 2026-12-04, review round 2 of issue 1904 amended revision 4 in place again with the same base. `subject_cut` of `PermissionAsked`, in `lgtm.link.v1` and `lgtm.v1`, became `subject_whole` with the same number, so that a subject that the report does not mark whole is never tested against a rule. `ReadWorkerRequest` in `tools.proto` gained `requests_from`, the position of the first open request that `read_worker` returns.
- On 2026-12-04, issues 118, 1819 and 1660 amended revision 4 in place with the same base. The link carries a screened vendor message on a failed start, turn or sign-in. It distinguishes an adapter's refused start report from an unavailable adapter, and it omits the display workspace outside the home folder.
- On 2026-12-04, revision 4 was amended in place with the same base. The runner includes screened workflow dispatch input descriptions in `DispatchInput.description` when it lists action files.
- On 2026-12-04, revision 4 gained an adapter refusal diagnostic on `AgentStartFailed` and `HarnessDescribed` with the same base. The website receives the diagnostic on the failed start's thread and in `HarnessChoice`.
- On 2026-12-07, the guided first run amended revision 4 in place again with the same base. `folders.proto` gained the commands `ScanFolder`, `ListChildren` and `MakeSigningKey`, their reports `FolderScanned`, `ChildrenListed` and `SigningKeyMade`, the messages `ScannedRepository` and `ChildFolder`, and the enum `SigningKeyRefusal`. `Command` and `Event` carry them in new arms. `CloneRepository` gained `parent_folder`, and `CloneRefusal` gained two values for a parent folder that is missing or cannot be written to.
- On 2026-12-07, the same amendment gave `GetPushTokenRequest` the field `clone_operation_id`, so that a clone of a repository on GitHub asks `GetPushToken` for its token. The comment of `GetPushToken` says that the token may come from the person's device sign-in to the shared LGTM Studio GitHub App, and that no command carries a token. The comment in `signins.proto` names `GetPushTokenResponse` among the messages that hold a secret. `GitIdentity` gained `sign`, and the comments of `GitIdentity` and `StartAgent.git_identity` say that the client sets the author and signing through the environment of the agent's processes.
- On 2026-12-07, a fix to the guided first run amended revision 4 in place again with the same base. `FolderScanned` gained `worktrees_left_out`, the number of linked Git worktrees that a scan found and did not report, and the comment of `ScanFolder` says how the runner tells a linked worktree. The public `ScannedFolder` gained the same field, so that the website can say how many worktrees it left out.
- On 2026-12-08, Models stage 3 amended revision 4 in place with the same base. The amendment adds assignment boundaries, continuation bindings, observed selections, and generation outcome reconciliation. Existing field numbers and types remain unchanged. The new agent quota and account refusal values require `Welcome.model_attempt_refusals`. Every stream sends `OTHER` to an older server, including during replay, while the durable report retains its precise reason. Legacy text generation sends `OTHER` for the new model error values. Governed text generation and `GenerationOutcome` require the runner's version 2 text capability, checked again at dispatch. A runner without the agent policy capability cannot receive a governed start. These rules apply in every deployment mode.
- On 2026-12-10, issues 2150 and 2151 amended revision 4 in place with the same base. `SignInFinished` gained `refusal_rule`, which names the fixed rule that refused a sign-in without carrying a token, code or terminal content.
- On 2026-12-10, registry sign-in added an optional menu selection to the ordered input stream in both deployment modes. The website also sends the number and Return for runners that read terminal input. The revision 4 record includes the registry account verification fields.
- On 2026-12-11, revision 4 gained an optional signed update instruction for managed runners. Only a runner advertising its platform artifact and digest can receive an update. A manual chat bound to an account revision requires agent start policy version 2. Older runners can still receive existing governed starts.
- On 2026-12-15, the Architecture amendment changed revision 4 in place with the same base. It added `architecture.proto`, the arm `architecture` at number 60 of `MachineCall` and `CallReply`, the arm `architecture` at number 70 of the tool request and result of `CallTool`, and the tool set `AGENT_TOOL_SET_ARCHITECTURE` at number 8. The description file `testdata/golden/link-architecture.txt` names the new messages and enums. An older runner answers the new machine call with `CALL_ERROR_KIND_UNSUPPORTED`, and the server then refuses the estimate and fails the job with a sentence that asks for an update. An older runner refuses a global chat with the new tool set, so the agent fails without a turn, and the job ends with boundaries that follow the folders. These rules apply in Personal and in Connect mode.
- On 2026-12-16, issue 2321 amended revision 4 in place with the same base.
  In both modes, a runner can claim one Claude renewal with a unique identifier in `GetSignInRequest`.
  A pending reply carries no material, and the runner retries with the same identifier.
  A renewal write needs the same identifier, runner, sign-in and base revision before the lease expires.
  The login revision separates a silent renewal from a replacement login.
  Older runners receive access credentials only and cannot publish a renewal.
- On 2026-12-16, issue 2325 amended revision 4 in place with the same base.
  In Personal and Connect, `StartAgent.import_lead` lets a runner list `record_design` for an import lead.
  The server checks the stored role and project before accepting a design.
  The optional `source_paths` on the request and the design file name supporting files and directories at the same commit.
  Older runners omit the tool for import leads.
- On 2026-12-16, issue 2326 amended revision 4 in place with the same base.
  In Personal and Connect, `ReadWorkerResult` carries the active turn's latest visible message, activity times, open tool kind and status, and optional Git counts.
  The server checks the calling lead on every read and omits the interim text from receipts.
  The existing last answer still describes a finished turn.
  Older runners ignore the additions and older servers leave them absent.
- On 2026-12-18, the Architecture parity work amended revision 4 in place again with the same base. `StartAgent` gained `map_tools`, which gives a lead, a team lead or a builder the tools `map_find`, `map_show` and `map_path`. The tools send the existing lookups of `ArchitectureToolRequest`, so no tool message changed.
- Every message, field and call has a comment that says what it is for.

On 2026-12-08, issue 2112 amended revision 4 in place with the same base.
`FolderRefusal` gained `FOLDER_REFUSAL_NOT_FOUND` to distinguish a missing path from a file.
The website enum `FolderScanRefusal` gained `FOLDER_SCAN_REFUSAL_NOT_FOUND`.

On 2026-12-10, issue 2164 added `details_unavailable` to a scanned repository in revision 4.
The website can show a discovered checkout while its branch and working-tree status are unknown.

On 2026-12-12, all deployment modes amended revision 4 in place with the same base.
A machine now uses its total memory to choose a default agent limit.
A complete `AgentStarts` inventory may hold 8,192 agents.
Only this inventory needs larger event and frame budgets.
Update both peers before running more than 64 agents on a machine.

On 2026-12-12, revision 4 gained `codex_external_sandbox` in `Isolation` and `ClientIsolation`.
In every deployment mode, a working Seatbelt probe may report that it can isolate Codex at the requested permission level.
When the field is absent or false, Codex still needs a nested sandbox below full access.

On 2026-12-12, revision 4 gained the optional merge check in all deployment modes.
A guarded local merge carries the tested branch and the expected commit.
The ordinary branch field stays empty so older runners refuse the command.
A successful merge can report the files changed since its first parent for test index proposals.

## How Actions and test assignments are authorized

On 2026-12-12, revision 4 gained workflow verification and owner approval in every deployment mode.
The website requests the complete workflow through `ListActions.review_path`.
The server checks the returned bytes against the listed Secure Hash Algorithm 256 (SHA-256) digest.
`SetActionApproval` records one approved digest per repository and workflow path.
The approval covers the workflow file across the repository's projects.
It does not cover the other files in the selected commit.
Withdrawing approval blocks new runs and pending deliveries.
It does not cancel a run that the runner already received.

Only a runner that advertises `Hello.verifies_action_workflow` may receive a `RunAction` command.
The runner compares the file from the requested commit with `RunAction.workflow_sha256` before requesting a token.
A command without a digest cannot start a run.

A machine that only runs tests can download the source of its assigned job.
It cannot receive agent credentials or run a checkout's Actions workflow.
Each reassignment gets a new job identifier, even when the same machine reconnects.
Reports and source requests for the interrupted assignment cannot affect its replacement.

## What a server must do beyond the messages

- Set the session cookie on `SignIn` with `HttpOnly` and `SameSite=Strict`, and clear it on `SignOut`.
- Answer a website on another origin only when that origin is allowed, and allow credentials for it.
- For a call in `lgtm.v1` that requires a session, return `unauthenticated` when the session is absent.
- Serve the page of a mockup as untrusted content. The page is an agent's output.
- Serve a running product as untrusted content too. Its pages are code that agents wrote. A frame's address is its own key and carries no session. The server gives each frame a port of its own. The website shows it in a frame with a sandbox, and the frame keeps an origin only when its address has another origin than the website. The server also passes on every path, every asset and every WebSocket of the product.

## Not here yet

On 2026-11-25, most of the website's records were not in the contract yet. Issue 1613 listed them and is closed. The tables above list the services that exist now.

## The staged Models contract

On 2026-12-08, Models stage 1 added the shared model-policy records and additive transport fields.
On 2026-12-12, revision 4 added the repository chat tools `propose_promotion` and `set_read_up` in all deployment modes.
Only the owner can approve a proposal through `ChatService`.

Revision 4 retains the existing development amendment baseline.
Existing field numbers and names remain unchanged.
Legacy direct choices are deprecated for governed requests.
Their removal must reserve both their numbers and names.

A new policy does not activate enforcement by its presence in generated bindings.
The server must negotiate version 1 for agent starts and version 2 for text generation.
Text version 2 includes durable outcome reconciliation and structured model errors.
A runner advertising only one capability cannot receive the other governed transport.
A governed selection requires an explicit model, effort, standard tier and exact credential binding.
A legacy text-only reply cannot satisfy a governed generation request.
Each encoded launch policy is limited to 2,048 bytes.
The full existing command and machine-call limits still apply.

In stage 1, the scoped settings and grant procedures were declarations for later stages.
`SettingsService` now implements `WatchModelDefaults` and `SetModelDefaults`.
Older settings writes must preserve absent model defaults after storage is implemented.
Legacy model-row writes must translate into the new scope store after migration.
They must not continue writing an independent preference.
A matching request-key replay returns its original result after current disclosure-access checks.
In stage 1, atomic grant consumption, attention history, continuation validation and discrepancy recovery still required storage and enforcement work.
[The model settings guide](../server/internal/modelpolicy/README.md) describes what the server does now.

On 2026-12-12, revision 4 gained proposal details on `write_end_result` and paged statement decisions on `read_task`.
The website sends each pending decision with the revision the owner read.
An older website can still agree a draft without pending proposals.
Plan reviews gained a blockers-only mode and optional inline plan measurements.
These additions apply in every deployment mode.

On 2026-12-13, the development amendment to link revision 4 added the `browser_tab` tool.
In each deployment mode, the signed-in desktop owner can share one tab with one running agent that has Studio tools.
A new grant replaces the previous grant on that server.
A grant ends when the desktop closes it or stops polling for 15 seconds.
The server keeps the grant and the pending command in memory.
Only the desktop holds the tab selection.
On 2026-12-13, click and fill began requiring an opaque reference from the latest read on the approved page.
An old positional selector is refused because a different control can occupy the same position.
Update the runner with the server to use these actions.
A page outside the desktop does not offer sharing.

On 2026-12-14, the development amendment to link revision 4 added the `submit_session_report` tool.
In all deployment modes, agents with Studio tools can submit a structured lesson when the owner enables session reports.
The server derives the agent and repository from the authenticated start.
An agent cannot decide a recommendation or select the review machine.

On 2026-12-24, the development amendment to link revision 4 added `no_lesson` to `submit_session_report`.
An agent gives either a lesson or the reason that its session has none.
`ListSessionReports` gained `unfiled`, the sessions that closed without a report, with the reason.
Both lists gained `assignments`, the names of the assignments that one report or one missing report covers.
`StopWorkerResult` gained `closing`, which says that the worker files its closing report before it stops.
These additions apply in every deployment mode.
`Prompt` and `CallToolRequest` gained `closing_request_id`.
The server gives each request for a closing report its own identifier.
The runner keeps that identifier with the turn of the request, and it returns the identifier with the report of that turn.
The agent neither sees the identifier nor sets it.
The server accepts a report only for a request that is still open.
`AgentStarted` gained `tool_guide`, the guide to the tools that the runner gave to the session.
`SaveDefinition` gained `cause` and `base_sha256`, so an approved suggestion, its withdrawal and the return to an earlier version are versions of a profile.
`GetDefinition` gained `draft`, the content that such a change starts from, and it returns the origin of a version and the files that a proposed version edits.
`WriteDefinitionFiles` writes the files of a proposed version into the repository's main checkout.
`ListSuggestedChanges` lists every suggestion of a profile with the runs and chats that received it.

On 2026-12-14, the development amendment to link revision 4 added the `AddonFolder` machine call.
In every deployment mode, the selected approved runner reads a folder or creates a Widget or Dashboard template.
The folder belongs to the runner, even when the website and server run elsewhere.
Only the screened `addon.json` travels back, in chunks up to a total of 512 kibibytes.
The server checks the manifest again.
A runner without this call needs an update to use folder add-ons.

On 2026-12-15, the development amendment to link revision 4 added an optional development site to `HttpExchange`.
Personal mode continues opening local pages directly on the desktop.
In Connect mode, a lead can open a development page on a Linux runner through the current browser session.
The server resolves the machine from the live project and start.
The runner verifies that the listener and accepted connection belong to that start before sending a request.
The desktop gives the guest a separate origin and keeps the Studio session and relay credentials out of the page.
Stopping the browser session revokes access.

The development server must bind to the IPv4 loopback address on a port of at least 1024.
The runner permits a self-signed certificate only on the connection it verified.
The relay reads pages and same-origin resources up to eight mebibytes each.
It does not forward cookies, form submissions, WebSockets, or calls to a second port.
A detached server outside the agent's process tree cannot be verified.
An older runner or a runner without process verification must be updated or use a reachable web address instead.
A standalone website cannot host the desktop relay.

On 2026-12-15, the revision 4 development amendment added ordered import deliverables to the owner question and tool call.
Only the server can bind an accepted question to a new project.
The stage descriptions also record the existing repository scan and setup commit operations.
Personal and Connect use the same messages.

On 2026-12-16, the development amendment to link revision 4 added `import_branch` to `CommitSetup`.
In Personal and Connect, Studio sets this field only for an approved import after verification.
The runner checks the clean worktree, branch and commit before creating the settings file.
The original manual operation on the main checkout leaves the field empty.
An older runner needs an update for automatic setup in a worktree.

On 2026-12-17, the development amendment to link revision 4 added the optional TerminalImage call at field 49.
It uses the existing credited upload stream.
The website sends images only for an owner shell through UploadTerminalImage.
A runner without the call cannot store a paste.
The website also receives a component's repository source path when available.
These changes apply to personal and shared installations.

On 2026-12-17, the development amendment to link revision 4 added optional preview selection to `ReadDesignRecordRequest`.
A preview selects a screen or component in the caller's saved record.
The response includes the revision, commit and browser observations.

On 2026-12-17, the development amendment to link revision 4 added the optional TerminalView call at field 50.
In every deployment mode, only the page holding input for the machine shell can replace or clear its current view.
The assistant can read the latest page, subpage, project and repository identifiers and window size for up to 45 seconds.
The older runner can still run the shell without this tool.

On 2026-12-18, the development amendment to link revision 4 added `setup_only` to `RepositoryScan` at field 1.
In Personal and Connect, repository chat can check the committed setup without discovering source files or loading test definitions.
An action still requests the full scan.
An older runner can ignore the request flag.
A runner that omits the setup read outcome must be updated before Studio can distinguish an absent file from an interrupted read.

On 2026-12-18, the development amendment to link revision 4 added `basic_base_branch` to `CommitSetup` at field 7.
In Personal and Connect, a runner advertises this operation through `isolated_setup`.
Only the new runner can create a basic setup on a separate branch from a read-only repository folder.
The website supplies the observed branch and commit for either choice.
A start after a skip must also identify the saved basic commit.

On 2026-12-19, link revision 4 added the Explorer worker role and the optional team_name field to StartWorkerRequest.
In Personal and Connect, import discovery requires an updated runner that can request an explorer.
The server assigns a read-only explorer to each discovery part and numbers explorers separately from builders.
Only a team lead start accepts a team name.
A replacement inherits the previous name.

On 2026-12-18, link revision 4 added the optional `discovery_part` to `StartWorkerRequest` at field 20.
In Personal and Connect, a direct import reports its assignments through `Project.import_discovery`.
A scout's report never counts as independent verification.
An older runner can omit the field.

On 2026-12-18, link revision 4 added the import scope question fields to `AskOwnerRequest` and `QuestionAsked`.
In Personal and Connect, the import lead can ask about products, coverage, original designs and feasible previews.
The server keeps the suggested choices separate from the owner's answer.
Only an explicit submission records a decision.
The website ignores suggested choices on direct harness questions.

On 2026-12-18, link revision 4 added a checked local fast-forward to `CommitSetup`.
In Personal and Connect, the runner offers local delivery only when Git reports no remotes.
A new full import records the displayed branch and base commit before starting.
The runner can advance that branch only to the verified import tip.
A basic setup requires a separate click and a single new setup file.
An older invitation gives no permission to merge.

On 2026-12-18, link revision 4 added basic setup delivery to `VerifiedImportPush`.
In Personal and Connect, the website shows the GitHub destination before the owner skips an import.
The runner can push only the expected basic setup file on the import branch.
The owner can ask Studio to merge the published commit or handle the merge on GitHub.
A later verified import can advance that same branch from the recorded basic setup.
A changed remote tip stops delivery.
An older runner receives no ordinary branch name to push.

On 2026-12-20, the owner decided that skipping an import no longer exists, so the basic setup is gone.
The contract reserves `basic_setup`, `expected_basic_commit`, `basic_destination`, `expected_basic_remote` and the response fields `basic_base` to `basic_destination`.
It also reserves `basic_base_branch` and `basic_only` of `CommitSetup` and `basic_only` of `VerifiedImportPush`.
A follow-up import still advances a setup commit through `previous_basic`.

## How a machine carries an import between checkouts

On 2026-12-18, Personal and Connect gained the same optional import fields.
A repository inventory identifies the parts that can be updated independently.
A setup request names only the parts the owner selected.
An empty list starts the ordinary import.
The server compares the test file from the selected revision with the file at delivery.
The server keeps the owner's preparation and test choices in its database.

Link revision 4 lets the runner verify the repository guide and the recorded asset paths when it commits setup.
An existing setup can be replaced only when its source revision matches the expected revision.
The runner checks Git object identities before it restores an interactive screen.
The server removes the portable asset index and raw test definition from the browser inventory.
A preview command can request isolated package preparation on its assigned machine.
An absent preparation flag leaves the environment unchanged.

### An authorized preview and a failed baseline

On 2026-12-19, link revision 4 gained two import tools in Personal and Connect.
On 2026-12-21, Personal and Connect separated permission to launch selected previews from permission to install packages.
The owner decides during Define, even when the packages are already present.
The active import lead and assigned team leads can use `start_import_preview` (60) on the project machine with Prepare when needed or Run with existing packages.
On 2026-12-31, Studio added the same tool to the import builder profile.
The server checks the named tool and the existing import permission for each call.
The builder cannot finish the import, defer the baseline or ask the owner for access.
A builder with a claimed writable build task can check one private preview in its assigned worktree.
The lead checks the integrated result separately.
Only Prepare when needed enables package preparation on launch or restart.
Skip previews permits neither action.
The server chooses the authorized worktree and keeps the existing preview definition intact.
The runner can report a source preparation failure in field 5 of `RunTestsRequest` before a baseline has a run identifier.
The same import lead can use `defer_import_baseline` (61) for that failed starting commit.
Studio records the deferral as an unexecuted baseline.
A deferral cannot replace an existing test run.

### Managed import checks

On 2026-12-19, Personal and Connect extended the existing revision 4 preview request.
Fields 8 to 10 of `ReadDesignRecordRequest` select a managed preview, its relative route and an optional screenshot.
A live request cannot also select a saved entry.
The launch and the active assignment determine who may see the page.
The server routes each resource to the runner's preview through the existing machine connection.
Field 4 of `ReadDesignRecordResult` carries at most 32 kibibytes of image data.
The harness receives an image block separately from the text.
An older runner omits the new fields and keeps the saved preview behavior.
The frozen tool source also covers the Explorer role introduced earlier that day.

### Rendered styles in a managed preview

On 2026-12-19, Personal and Connect added four optional style inputs to the revision 4 preview tool.
Field 11 of `ReadDesignRecordRequest` selects one element, with the root as the default.
Field 12 names up to 16 Cascading Style Sheets (CSS) properties to measure after any clicks.
Field 13 applies up to four explicit root data attributes to the isolated page before interaction.
Field 14 selects a light or dark browser preference.
The browser returns the values in `browser.computedStyles` and the observed font status in `browser.fontFaces`.
A failed measurement reports `browser.styleError` and supplies no values.
The runner discovers the local web protocol once per launch.
It pins the development certificate for an encrypted connection.
Only a running launch can supply content.
The server can wait briefly for the same authorized launch to finish starting.

### Import tool profiles and repeated requests

On 2026-12-19, Personal and Connect extended revision 4 with optional fields.
Fields 94 and 95 of `StartAgent` identify team leads and import workers.
The server still enforces access for older runners that omit these flags.
Field 4 of `StartImportPreviewRequest` explicitly retries a failed launch.
Field 3 of its result reports the failure to the caller.
Field 3 of `RunTestsResult` identifies an earlier import baseline when no new tests ran.

### Test worker capacity

On 2026-12-19, Personal and Connect extended revision 4 with optional measurements.
Field 12 of `ListTests` and field 16 of `RunTestPart` can lower a runner's worker count.
Zero keeps the existing runner setting.
Fields 7 to 9 of `TestPartEnded` report the group peak in bytes, the peak worker count and a fallback peak for a single command.
Older runners omit these measurements and ignore the new ceiling.

### Import discovery and approval

On 2026-12-21, Personal and Connect added direct import fields to link revision 5.
Field 11 of `ArchitectureScanStatus` carries a bounded preview of observed files and imports for the current job.
Fields 63 and 64 let the Repository agent restore and permanently delete archived projects at the owner's request.
Field 65 lets the Import lead read the owner's saved Extras choices and the suite keys for the baseline.
Field 5 of `WriteEndResultRequest` lets the import lead confirm the scope after discovery and the applicable owner decisions.

On 2026-12-21, link revision 6 added five user interface import tools. In every deployment mode the runner captures a managed preview and the server writes the design.

On 2026-12-23, link revision 7 renamed the machine program from client to runner in every message, field, enumeration and call.
The same revision added `sprint_id` at number 19 of `TaskSummary`, so that a lead can add a task to an earlier sprint (issue 2559).
The same revision added `host_key` to the join, so that the server refuses a second runner on the computer of its own runner.
Every field number, enumeration value and type stayed the same.
Website revision 3 carries the same names, and `RunnerService` replaces the earlier machine service.
The keeper protocol and the signed update message use the same names.
Fields 2 and 3 of `FinishImportRequest` carry one lesson of the import, or the reason that it has none.
While session recording is on, the server refuses to end an import without one of them, unless the same start already submitted a report.
Field 81 of the tool calls is `save_handoff`, which answers a requested handoff.
`AgentService.RequestHandoff` asks an agent for one, and field 49 of `Agent` tells whether its last turn saved it.
A turn that was cancelled, refused or signed out never looks like a saved handoff.
In every deployment mode, a server or a runner of revision 6 is refused before work starts, and a website of revision 2 names the difference instead of connecting.

On 2026-12-24, agent profiles and workflows became versioned data, as [docs/workflows.md](../../docs/workflows.md) describes.
Field 100 of `StartAgent` names the exact Studio tools of a start, and the runner offers no other.
Fields 100 and 101 of the tool calls are `return_result` and `decide_step`.
Field 100 of `StartWorkerRequest` names a place of the workflow, and fields 100 and 101 of its result report a start that waits.
`CreateProjectRequest.without_repository` makes a project whose files live in a private folder on its machine.
A response never carries the identifier of that folder, so the test settings take a project instead.
The rules are the same in every deployment mode.
These changes raise the link to revision 8 and the website contract to revision 4.
A server or a runner of revision 7 is refused before work starts, and a website of revision 3 names the difference instead of connecting.

On 2026-12-25, field 200 of `StopAgent`, `may_refuse`, marks a stop that nobody asked for.
The runner refuses such a stop while the terminal of the agent holds unsent text.
A runner now reports the end of a stopped test job also when it does not have that job.
These changes raise the link to revision 9, and the website contract stays at revision 4.
A managed and approved runner of another revision gets its signed update, and then its link is refused.

On 2026-12-25, an amendment to link revision 9 added field 102 of the tool calls, `submit_discovery_report`.
An explorer of an import hands in its report with it, and the server saves the report and marks the part reported in one write.
The report stays when the turn is cancelled or errors afterwards.
`ReadWorkerResult.last_answer` carries the report to the import lead.
When a later turn of the explorer answered, `last_answer` carries that answer, and field 22, `discovery_report`, carries the report.
Field 141 of the tool calls, `turn`, names the turn that handed the report in, so a late call never replaces a newer report.
The rules are the same in every deployment mode.

On 2026-12-26, an amendment to link revision 9 added the scope of a statement and two fields to `WriteEndResultResult`.
Field 8 of `StatementSpec`, `scope`, declares what a statement of a direct import covers.
A `StatementScope` names the repository guide, the original design and up to 512 cells, and a `StatementCell` is one component of the saved inventory with one extra.
The server refuses a statement of a direct import without a scope, except an exclusion or a proposal.
Field 3, `approved_by_extras`, tells the import lead that its confirmed scope lies inside the saved Extras and that the import has started.
Field 4, `owner_decides`, names what the saved Extras do not approve, and the import then waits for the owner.
Fields 8 and 9 of `EndResult` give the website the same two facts, `agreed_by_extras` and `approval_reasons`.
Field 12 of `Statement`, `outside_extras`, marks a statement that declares a cell which the saved Extras do not import now.
The rules are the same in every deployment mode.

On 2026-12-27, an amendment to link revision 9 added field 288 of `RecordUiInventoryRequest`, `nothing_to_draw`.
It holds the reason why a selected interface path has nothing to draw.
A request with this field names only its cell, and its result holds no item.
The server refuses the field when its records hold a screen or an interface component of the path, and it names them.
The rules are the same in every deployment mode.

On 2026-12-28, an amendment to link revision 9 changed `add_ui_flow` to save a list of clicks on one captured screen.
The same revision also accepts `pages` instead of the top-level `screen_key` and `links`.
Each of the 1 to 32 entries gives a distinct `screen_key` and its own `links`.
The reply lists the pages in request order, each with its key and either the saved links or a refusal sentence.
Each entry in `links` names one unique `layer_name` on the page or one placed component by `instance_id`.
The server saves each screen’s entire list together and returns the source and destination nodes in request order.
The website contract stays at revision 4.
The rules are the same in every deployment mode.

On 2026-12-29, an amendment to link revision 9 added the optional design session capability in every deployment mode.
A runner with the Agents role and an installed OpenPencil helper sets field 2 of `ServeOpen`.
Call 51 prepares a tool result against the current drawing and keeps any proposed edit on the runner.
A refused tool returns its screened explanation without a proposal.
The server rechecks permission, checkout and revision before sending changing call 52.
The runner checks the actor, path, base and proposed digests before accepting the edit and records the reply for a retry.
On 2026-12-30, call 51 gained `actor_name` for presence and `save` for a request to write the shared drawing in every deployment mode.
The `openpencil` tool reports `saved: false` while an accepted edit is pending export.
Its `save` operation requires permission to edit and returns the file digest in `base_sha256` of `PreparedDesign` with no tool result.
When the server abandons a proposal before saving, call 53 releases it using the same identity checks.
The runner also expires unanswered proposals if either side disconnects.
A runner without the capability continues using the existing editor service.

### Stalls, waits and pauses

On 2026-12-29, an amendment to link revision 9 added two tool calls for the leads.
Field 110 of the tool calls, `wait_for_work`, records that a task or a sprint waits on purpose for other work of the project, or ends that wait.
Field 111, `pause_team`, stops every agent of a team of the caller at once, or starts again exactly the agents that the pause stopped.
Fields 110 and 111 of `WorkerSummary` and of `ReadWorkerResult`, `paused` and `finished`, tell a lead why a stopped worker stopped.
On the website contract, `PauseProject` and `ResumeProject` do the same for a project or for one team of it.
`Project.pause`, `Team.pause` and `Agent.paused` show a pause, and `Team.finished` and `Agent.finished` show work that is done.
`Project.stall` is the one stall notice of a project, and `Project.waits` lists the waits.
A stall notice is not a request, so it takes no answer.
Each piece of stalled work names its cause and the one action that a person can take, and `ActOnStalledWork` carries that action out.
Work of the kind `DELIVERY` waits for the owner in Deliverables.
`StalledWork.revision` names the assignment and the starts that the notice shows.
The call sends that revision back, and the server refuses work that was assigned, started, stopped or paused since then.
`AgentPause` counts the agents of the pause and those that have stopped, and names the machines of the others.
The website contract stays at revision 4.
The rules are the same in every deployment mode.

### Import progress and deliverable numbers

On 2026-12-29, field 5 of `WriteEndResultResult` gave the import lead the number and short title of each deliverable.
Fields 13 and 14 of `Statement` give the website the same pair for chat references and approvals.
Editing the requirement or renaming the sprint leaves the deliverable title unchanged.
An amendment names the original deliverable and keeps its own statement number for the decision.
A same-vendor permission names the import lead and the blocked candidate assignment.
The permission expires when the candidate or the selected reviewer changes.

Fields 11 to 13 of `GetImportProgressResponse` separate independent reviews, delivery and drawing work from automatic checks.
The independent review has one row per assignment, even when another reviewer must take over.
Field 102 of `Agent` groups these rows in the review team.
The agent that started the reviewer still controls its work.
The drawing list names the team, the current state or page, and the number processed.
A finished entry shows the most recent completion.
Only a complete import finishes the delivery step.
These rules apply in every deployment mode.

### How the repository shows a finished import

On 2026-12-29, link revision 9 gained three fields for import results.
In every deployment mode, `ResolveObjects.preview_dependencies` includes local files in the digest of each preview page.
The runner follows static references in pages, stylesheets and scripts without running the code.
The setup records the dependencies and the Git object of each file.
The runner resolves paths inside the same folders as the preview frame.
A folder reference includes its index page when one exists.
A clear reference to a missing or inaccessible local file blocks delivery.
A bare stylesheet import counts as local only when the file exists relative to the stylesheet.
An unresolved template, a package name or a script the parser cannot read does not block delivery.
The agent receives the repository path in `CallError.preview_path`.
A file outside the folders served by the preview gets a different refusal from a missing file.
If the reference leaves the repository, the same field carries the reference for the agent to correct.

The runner checks the same files when it reads the setup.
A missing or changed file leaves only the affected previews out of the restored record.
The server compares `RepositoryInventory.stale_assets` separately from the setup file so it also notices a repair.
Only the original folder can refresh previews when the setup file is unchanged.
That refresh leaves the saved setup commit, newer records and trigger approvals alone.
Returning from a feature branch restores the previews that match again.
The drawing depends on the design contract, tokens and other recorded inputs.
The introduction and the navigation guide in the design folder describe how to review the product.
Changes to those guides leave the drawing current.
When a drawing input changes, the same drawing stays available with `DesignFile.outdated` set to true.
The field `uncommitted` still describes changes to the drawing in the working folder.

On 2026-12-29, Studio separated the display of a verified result from the delivery of an import.
Only the owner can end an import with delivery still open.
The import stays partial so the owner can retry delivery.
Studio shows its verified result when delivery is the only remaining work.
When a finished import stays on its branch, `RepositoryScan.setup_commit` reads the verified commit in the original repository.
The server can then show the drawing and previews without switching branches or changing the working folder.
A newer repository record takes precedence.
A temporary read failure keeps the result pending.
A permanent refusal or a missing commit ends the automatic attempt for that result.
The next delivery can still arrive as a squash.

### Tool installations and the account check

On 2026-12-29, an amendment to link revision 9 added field 65 of `Event`, `agent_start_installing`.
A runner sends an `AgentStartInstalling` before it installs a development tool for a start.
It sends the report once more with an empty `tool` when the start no longer waits.
The server counts the time limit of the start from the last report, and gives an installation ten more minutes.
Field 103 of `Agent`, `installing_tool`, gives the website the name of the tool while the start waits.
The same amendment added the reason `AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED` and its website value `AGENT_FAILURE_REASON_ACCOUNT_CHECK_DIED`.
The reason says that the harness did not start or died during the account check, and it says nothing about the account.
The website contract stays at revision 4.
The rules are the same in every deployment mode.

### Find previews and start the first product

On 2026-12-30, an amendment to link revision 9 added the read-only machine call `FindPreviews` at field 54.
The website contract stays at revision 4.
In every deployment mode, `PreviewService.FindPreviews` offers definitions only for an empty project or repository.
The website returns those candidates in order with `StartFoundPreviews` and a request key.
The existing watch shows the saved definitions and the state of the first launch.
The runner advertises `verifies_found_previews` in its greeting.
A runner without this capability receives no launch that depends on checking a discovered script.
The optional `RunPreview.found_script` distinguishes an adopted command from a manual command or an import.
An empty value denotes a copied repository command.
A nonempty value identifies the package script or the sample site that the runner must verify for the first launch.
Later starts use the saved command without this field.
On any start by the owner outside an import, the runner can prepare missing packages for a matching product.
The installation has ten minutes of its own before the product’s readiness check starts.

On 2026-12-30, link revision 9 also gained the optional `RecordMocksRequest.preview_site` at field 289.
Its `MockPreviewSite` message holds the command to run from the repository root and the listening port.
In every deployment mode, the import saves this entry in the portable mockup record.
Discovery offers the site first and checks both values before launch.

### Resuming an idle session

On 2026-12-30, an amendment to link revision 9 added field 220 of `AgentStarted`, `can_resume_session`.
The runner sets it when the harness can reopen the session.
In every deployment mode, the server keeps the process running when this field is absent or false.

### Identifying unaffected work during an import

On 2026-12-30, an amendment to link revision 9 added fields 5 and 6 to `ArchitectureProbe`.
The server requests the names of recorded components and the source paths of their consumers.
Fields 14 to 17 of `ArchitectureProbeReply` report the unchanged and changed names, the files compared and the independent sources.
The server checks the complete answer against the same inventory and committed history.
Field 286 of `ImportRemainder` carries the keys of the unaffected drawing items through a refresh at that revision.
Missing evidence grants no exemption from a check.
These rules apply in every deployment mode.

### Updating a harness on connected machines

On 2026-12-31, an amendment to link revision 9 added fields 3 to 6 of `HarnessInstallOutput`.
The command identifier ties the pinned version, download percentage and end of the download to one attempt.
The end of the download carries the time when the newest part came to the machine, and an agent that started before it runs older parts.
Field 201 of `StopAgent` lets the runner refuse an update during a tool call or an open request.
These rules apply in every deployment mode.

### An answer that stops an agent

On 2027-01-01, an amendment to link revision 9 added field 4 of `QuestionOption`, `stop_agent_id`.
A lead names the agent in an option of `ask_owner`, and the server writes the label of that option.
The stored question keeps the field, so the owner's answer stops the agent that the question named.
The public `QuestionOption` reserves the number, because the label tells the owner which agent stops.
These rules apply in every deployment mode.
