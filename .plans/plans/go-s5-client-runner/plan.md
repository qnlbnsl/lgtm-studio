---
topic: go-s5-client-runner
status: attack
tier: M
created: 2026-11-28
updated: 2026-11-28
epic: go-rewrite
---

# The client runs the first project lead

## The first lead runs in its reserved checkout

Sprint 5 lets a machine run the first real project lead. The client starts Claude Code in the reserved repository and streams its answer. The owner can send another message while it is idle, cancel a reply, stop the lead or create an empty repository.

A lead keeps its checkout until the client has verified that the process group is gone and saved the fact that the same start cannot run again. The client reports the starts it still holds on each approved connection. If it dies, the next process verifies that earlier groups are gone before it connects.

Adapter preflight checks the pinned recipe under Linux and macOS services before the affected items are dispatched. It must establish both sign-in and the session directory guarantee. Automated tests use a scripted agent. Cancellation before the initial goal still needs a ruling on what the start receipt can prove.

## Key decisions

The session and its tools use the checkout the server reserved. A local claim lasts until the client has confirmed group exit, recorded a refusal to start the same lead again and numbered the cleanup report.

The adapter uses the machine user's existing sign-in. A connection drop leaves the lead running. After saving the server's mark, the client replays retained events and reports the starts it still holds.

Full log in [decisions.md](decisions.md).

## Workstreams

### A lead holds the exact checkout and a new repository starts empty

A redirected or already held checkout is refused. Creation makes one empty Git repository on `main` and leaves existing names alone.

### Claude Code answers, cancels and stops under a guard

The guard ends the group even while the output buffer is full. The sender screens and drains accepted output in order.

### The client reports current starts after reconnecting

The server uses the fresh list to reconcile its records. An older receipt keeps its original watermark.

## Rollout order

1. The orchestrator assigns adapter preflight and records one accepted recipe per target before dispatching the affected items. The reviewed and generated Sprint 5 contract is available before any client work item builds against it.
2. Build the checkout, creation, adapter, guard, session and output units behind local tests. Assemble the runner and its revision 3 link once their local interfaces are available.
3. Integrate revision 3 as one slice with the client inventory emitter, server validation, application and startup assertions, the relay observer and all active peers. The orchestrator proves the slice on a private host stack with its own project name, state folder, image tag and loopback port. Paired tests use PostgreSQL.
4. The owner runs A22 on the deployed stack with a signed-in machine and a repository added through the website.

---
<!-- ⛔ implementation details and gate evidence below; owner overview is complete -->

<details><summary><b>Implementation details (gates 2, 3, 5, 6, 8)</b></summary>

**WS-1. A lead holds the exact checkout and a new repository starts empty**

The reserved `StartAgent.resolved_path` stays pinned through the session. Creation reports can outlive the web request.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 1 | The exact checkout and expected first commit open through one held directory. A missing directory gives FOLDER_MISSING. A redirect with the same commit or a physical alias gives FOLDER_CHANGED before the goal. | `TestSprint5ReservedCheckout`, `TestSprint5CheckoutClaim` and `TestSprint5OpenedDirectoryLaunch`. |
| 2 | A fresh name produces one direct child with an unborn `main`. Existing names are unchanged, and ambiguous publication gives no fixed refusal. The pinned first commit can support a second lead after confirmed release. | `TestSprint5MakeRepository`, `TestSprint5MakeRepositoryAmbiguity` and `TestSprint5UnbornRelease`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 1 | Pin the reserved directory and the reported creation root. Track claims and collect commit evidence at release. | New `folders/reserved.go` beside `folders/checkout.go` at `openFolderDirectory`, `openAnchoredDirectory` and `checkoutView.facts`. New `runner/claims.go` follows descriptor identity at `sameFolderFile`. |
| 2 | Initialize and publish a new empty repository and build its report. | New `folders/make_repository.go` beside `folders/inspect.go` at `Inspect` and `folders/checkout.go` at `installedFolderGit` and `runFolderGit`. Native publication files follow `link/clock_linux.go` and `link/clock_darwin.go`. |

**Item 1. Open the reserved checkout and claim it**

This medium backend item uses `client/backend`. Parallel with 3 and 6. Foundation R1, R2 and R9. Covers folder hold and release under A1, A9, A12, A15, A17 and A19.

Create `src/client/internal/folders/reserved.go`, `src/client/internal/folders/reserved_test.go`, `src/client/internal/runner/claims.go` and `src/client/internal/runner/claims_test.go`. Use `folders.OpenReserved(ctx context.Context, path string, firstCommit *string) (*folders.Reserved, linkv1.AgentReportReason)`. A successful `Reserved` exposes `Dir *os.File`, `Path string`, `Branch *string` and `Unborn bool`. The caller owns the descriptor. Provide `(*Reserved).FirstCommitAtRelease(context.Context) *string`. Expose `folders.OpenRepositoryRoot(ctx context.Context, configured string) (*os.File, string, error)` for the canonical, opened creation root. The caller checks whether a root or path is safe to report or use through the filter in item 6.

Reuse the descriptor walk and folder inspection's first-commit selection. The saved canonical path, opened path and actual worktree root must agree. Absent first commit is valid for a verified unborn checkout. Missing gives FOLDER_MISSING. Redirection, unusable path, changed root or commit, and a conflicting claim give FOLDER_CHANGED. Keep the descriptor through cleanup. The guard enters it and checks physical identity before launch. Item 5 proves the session and tools use it. Issue 1718 covers indistinguishable replacements before open. (critic-r1 1)

Reserve the accepted start before pausable work and claim both the saved path and the device and inode under lifecycle ownership. Keep both claims and the slot until cleanup numbering. Journal an unborn checkout's identity. After full exit, recheck the same checkout for its first commit. Recovery may open a new descriptor only for the saved path and identity. Omit unsafe or unverified evidence.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5ReservedCheckout` in `reserved_test.go` | Open real scratch repositories with a committed branch, an unborn branch and a detached head. Compare first-commit presence and branch. A same-commit symlink redirect and a changed commit refuse as FOLDER_CHANGED, a deleted path as FOLDER_MISSING, and the unchanged control succeeds. An ordinary nested directory cannot masquerade as the top. A stub fails the unchanged control. |
| `TestSprint5CheckoutClaim` in `claims_test.go` | Hold the first descriptor while reopening the same inode under another canonical name. Try the same path as a separate case. Both claims fail until a simulated successful buffer commit. A changed inode at the held name also refuses. A stub grants a second claim. |

Risky for checkout ordering and identity. Remove either physical or path comparison in a separate trial. Release after group exit but before the mocked buffer commit in another trial. Require the relevant focused case to fail.

**Item 2. Create and report an unborn repository**

This medium backend item uses `client/backend`. After 1 and parallel with 3–6. Covers A17 and both proved and unknown creation outcomes. Create `src/client/internal/folders/make_repository.go`, `src/client/internal/folders/publish_linux.go`, `src/client/internal/folders/publish_darwin.go` and `src/client/internal/folders/make_repository_test.go`. The implementation exposes `folders.MakeRepository(ctx context.Context, configured string, command *linkv1.MakeRepository, opts folders.RepositoryOptions) (*linkv1.FolderFacts, linkv1.RepositoryRefusal, error)`. Facts mean verified success. A fixed refusal means this attempt left no usable new folder. Item 2 defines and returns `folders.ErrRepositoryExpired` when the final clock check declines before publication. Other errors mean outcome unknown. Item 8 reads those results and supplies `RepositoryOptions.CanPublish func() bool` using the snapshotted server clock. The other options are `SafeKey func(string) bool`, `InitGit func(context.Context, *os.File) error` and the optional `AfterPublish func(context.Context)` before verification. (critic-r1 8) (architect-r1 5)

Validate the name as 1–128 bytes of letters, digits, dots, dashes or underscores in the American Standard Code for Information Interchange (ASCII). Exclude `.` and `..`. Compare `expected_root` with the canonical opened configured root. Screen both the name and the joined direct child's path before mutation. The joined path must fit 8,192 bytes. Classify a root mismatch or unsafe path as `REPOSITORY_REFUSAL_PATH_NOT_USABLE`, an unreadable directory as `REPOSITORY_REFUSAL_NOT_READABLE`, any pre-existing entry as `REPOSITORY_REFUSAL_NAME_EXISTS` and verified Git initialization failure as `REPOSITORY_REFUSAL_INITIALIZATION_FAILED`.

Create a private staging directory under the opened root. Run trusted Git against that opened staging directory with an empty template and an explicit initial branch `main`. Reuse the existing trusted executable, environment and output restrictions. The staging directory is the current working directory of this Git invocation. Implement `folders.InitRepositoryMain() int` for the private `folder-init` role and `folders.RunRepositoryInit(ctx context.Context, helper string, dir *os.File) error` for its descriptor handoff. The helper uses `fchdir` on the inherited directory and launches trusted Git there. Item 9 adds the entry point to the client executable. The item 2 tests re-execute their own test binary as the helper. Publish with `unix.Renameat2` and `RENAME_NOREPLACE` on Linux, and `unix.RenameatxNp` and `RENAME_EXCL` on macOS. When preparation ends, freshly walk the configured root and check it still names the held root and the staging entry still names the initialized child. Refuse PATH_NOT_USABLE on proven mismatch before publish. Call `CanPublish` at the final boundary. Treat clock uncertainty and equality as expired. Publish only into the held root and recheck the configured name and child afterward. Flush the new directory and parent before success. A root move during the check-to-rename interval is possible. If publication occurred or might have occurred and verification fails, leave the directory inspectable and return unknown. Retire only owned staging contents. (threat-r1 7) (critic-r1 8) (architect-r1 5)

Success returns `FolderFacts` with the exact canonical joined path and the requested name, both branch fields `main`, `clean=true`, no origin or first commit, and `remote_omitted=false`. The link fills `RepositoryMade.operation_id` and `command_id`. Item 9 prepares the default root before publishing it in `Facts.repository_root` and withholds an unsafe or unavailable root.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5MakeRepository` in `make_repository_test.go` | Use a scratch root and actual Git. Read `HEAD`, verify the absent commit and origin, run status and compare the returned direct-child facts. Check the accepted name and exact byte limit, invalid and escaping names, an occupied file, directory, and symlink, plus a different root. An existing entry and a control outside the root keep their contents. |
| `TestSprint5MakeRepositoryAmbiguity` in `make_repository_test.go` | Inject Git failure before publication and a delayed/error observation after publication. The first yields INITIALIZATION_FAILED and no usable named repository. The second yields unknown, and inspection can attach the usable repository. Expire immediately before rename and require ErrRepositoryExpired and no final name. Move the root while Git is paused and require neither the old nor the replacement root to gain the final name. Hold a concurrent creator before publication and prove its entry survives and this attempt refuses NAME_EXISTS. |

Risky for filesystem and outcome ordering. In separate temporary trials, replace no-replace publication with replace, accept a mismatched expected root, or return INITIALIZATION_FAILED after ambiguous publication. Require the respective assertions to fail.

**Design artifact.** Text brief is the design and contract fold. No screen changes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A directory changes between reservation, verification and launch. | High | Pin the descriptor, compare physical identity, keep both claim keys, and prove the unchanged and redirected cases. |
| A late report calls an already published repository a refusal. | High | Publish once, verify the exact path, and use unknown when evidence is ambiguous. |

**Verify.** Workers and both native hosts use `go test -race ./src/client/internal/folders ./src/client/internal/runner -run '^TestSprint5(ReservedCheckout|CheckoutClaim|MakeRepository|MakeRepositoryAmbiguity)$' -count=1 -v`. A worker needs local Git, helper re-execution and a filesystem with native exclusive rename. If any prerequisite fails, the orchestrator runs the entire selector. Require each named test to run and pass.

**Rollout detail for steps 2 and 3.** Land the folder units before wiring new commands. On both hosts record `git --version`, then run `git -C "$SCRATCH_REPO" init --initial-branch=main` in a fresh scratch directory. Require exit zero and `git -C "$SCRATCH_REPO" symbolic-ref --short HEAD` to print `main`. Run the two creation tests on each target filesystem for native no-replace behavior. (architect-r1 8) (critic-r1 11) (logic-r1 11) (threat-r1 10)

**WS-2. Claude Code answers, cancels and stops under a guard**

One verified adapter session runs under the service user. Local stop acts immediately while the sender waits to commit accepted output.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 3 | The exact pinned artifact runs under the service user on both native hosts. A different hash produces no execution marker. The same protocol is exercised by an offline scripted agent. | `TestSprint5AdapterPin`, `TestSprint5ScriptedAgent` and the installed-service preflight below. |
| 4 | Client death, guard-first exit or stop leaves no managed member. The startup record precedes spawn. Replacement Hello and release follow proof of group exit. | `TestSprint5GuardJournal`, `TestSprint5GuardNative` and `TestSprint5NativeRecoveryBeforeDial`. |
| 5 | The session and tools use the held directory and the chosen mode before the goal. The encoded description including its cut marker fits 32,768 bytes. A signed-in base without auto yields OTHER. Permission requests select reject_once or cancelled and emit a screened refusal note. | `TestSprint5Description`, `TestSprint5SessionSetup` and `TestSprint5PermissionRefusal`. |
| 6 | Split planted secrets are masked. Unmasked text is recovered at exact filtered offsets across 16,384-byte pieces and 32,768-byte items. A stop kills while a full buffer pauses reads, and accepted output drains before the release. | `TestSprint5OutputLimits`, `TestSprint5OutgoingSecrets`, `TestSprint5CredentialRefresh` and `TestSprint5FullBuffer`. |
| 7 | The first prompt and its result stay ordered when the adapter replies immediately, and exact-turn cancellation covers a withheld prompt, a stale turn, a lost terminal report and an ignored cancellation. | `TestSprint5FastStart`, `TestSprint5TurnCancellation`, `TestSprint5StopBeforeSpawn` and `TestSprint5UnbornRelease`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 3 | Verify and cache the pinned upstream distribution. Supply a scripted agent for tests. | New `runner/adapter.go` beside `internal/harness/scan.go` at `scanHarness` and `DefaultScanOptions`. New `clienttest/testdata/scripted-agent/main.go` follows `deploy/test/streamprobe/main.go` at `main` as a test executable. |
| 4 | Start and recover a guarded process group through the client binary. | New `runner/guard.go`, `runner/guard_linux.go` and `runner/guard_darwin.go` follow `state/atomic.go` at `WriteAtomic` and the native switch at `link/clock_linux.go`. `cmd/lgtm-client/main.go` at `runContext` and `main`. |
| 5 | Describe the available choices, configure the session and answer permission requests. | New `runner/acp.go` and `runner/describe.go` follow `internal/harness/scan.go` at `readVersion` for a subprocess boundary and the pinned upstream protocol sources in [scouting.md](scouting.md). |
| 6 | Extend the existing filter and implement the ordered streaming output. | `link/filter.go` at `OutgoingFilter`, `TextStream` and `encodeFilteredReport`. `app/outgoing.go` at `claudeSignInReader` and `newOutgoingLogger`. New `runner/output.go` follows `link/report.go` at `reporter.publish`. |
| 7 | Serialize the lifecycle and release evidence per start. | New `runner/runner.go` and `runner/turn.go` follow `link/commands.go` at `commandHandler.handle` for durable command admission and `link/folder_command.go` at `finishFolder` for report-before-result. |

**Item 3. Pin the adapter and supply the scripted agent**

This medium backend item uses `client/backend`. Parallel with 1 and 6. Foundation R2, R9 and R11. Covers A14 and fixtures for A1–A18 and A21. Create `src/client/internal/runner/adapter.go`, `src/client/internal/runner/adapter_pins.go`, `src/client/internal/runner/adapter_test.go`, `src/client/clienttest/testdata/scripted-agent/main.go` and `src/client/clienttest/testdata/scripted-agent/main_test.go`.

**Adapter preflight, outside the work items.** A person assigned by the orchestrator runs it on disposable native Linux and macOS hosts. Use the pinned Agent Client Protocol (ACP) registry release `agentclientprotocol/claude-agent-acp` tag `v0.113.0`, commit prefix `764fb84`. Compare the archive and executable digests before launch. Copy the installed `lgtm-client.service` or `dev.lgtmstudio.client` LaunchAgent definition to a temporary user service using the same account and allowed environment. Set its program to a disposable local driver with pipes to the candidate. Start `lgtm-acp-preflight.service` with `systemctl --user start lgtm-acp-preflight.service` after loading the unit. On macOS use `launchctl bootstrap "gui/$(id -u)" "$PREFLIGHT_PLIST"` and `launchctl kickstart "gui/$(id -u)/dev.lgtmstudio.acp-preflight"`.

The driver initializes version 1 with item 5's capability, opens a scratch session with no external tools and sets `auto`. Before sending a prompt it checks the directory binding in item 5. Send one benign prompt with a relative-file observation to verify actual tool location and sign-in, including the rename control. Record whether streamed text matches the header order in item 6. Record only the target, selected digests and arguments, service user match, environment key names, mode, framing and outcome. Require an exit-zero driver result and no managed child after stopping the service. In the corrupt-artifact control require refusal without an execution marker. Stop and remove the temporary unit, or boot out the temporary LaunchAgent, then verify child absence. This manual preflight can use the provider. All automated proofs use the scripted agent. A failed recipe changes the pins and launch specification in item 3, the handoff in item 4, the protocol or directory proof in item 5 and the decoder profile in item 6 as applicable. (critic-r1 1, 3, 10, 11) (architect-r1 6, 8) (logic-r1 9, 11)

Try the verified adjacent companion first. If needed, generate the upstream `CLAUDE_CODE_EXECUTABLE` override from a verified installed executable. If standalone fails, try `@agentclientprotocol/claude-agent-acp@0.113.0` on Node.js 22 or later. The archive pin is `sha512-fXX8ulGhIg8qHNsy8iQgPV1ZtISwUSqIAmc0/CN2CgiAeMP1wOn0xbzwwOIKLXqoiNoOkvreT2dqvMhwSFKClw==`. Record the exact runtime, entry point and complete integrity lock per target. Install that offline closure with package scripts disabled. Report any failed target to the orchestrator. Build only the passing recipe.

Secure Hash Algorithm 256-bit (SHA-256) pins follow. Asset names start `claude-agent-acp-`. Go `amd64` is release `x64`. Select the native Linux loader, preferring the GNU C Library when both it and musl are usable. Preflight records one selection per target. Unsupported targets fail adapter missing.

| Asset suffix | Archive digest | Adapter digest | Companion digest | Adapter and companion sizes in bytes |
|---|---|---|---|---|
| `darwin-arm64.zip` | `68064a101b35cb4b671861270909435c083fdcd35701043394d6e376b192b482` | `bf613014aa60443a256a2d8168544c02694f1015e09bbbd9c928955b331f63d9` | `4874591dc39bff1188921b82cbeb8a44e3a33b0f92c888b3d43639b9344101f7` | 92,660,610 and 381,464,176. |
| `darwin-x64.zip` | `3ecfe12daa3171bc9a2dbdb07b616ac053e360aa548f69c61f051b8450d9078b` | `a4d625c2d5c3cac926865b94673d6f98f3ec8240ccb5d3c85f79773d1ab8da60` | `b5248771cfdcdb2907f7382b748590c976439daffb4bb1f32f2888fc12a06eba` | 101,724,464 and 396,717,152. |
| `linux-arm64.tar.gz` | `b695145e2ef07bb8ff9ce8aa9277e5538ff834a6c625fc4b5710116ded228abf` | `252c45f913e0ceb5c89d9f8af27006e21d9c326641e145824cb12fe921718931` | `3e5afea76cf6ed53f42076d8b175c4ee3d9ab34cd9b90452da115d21ad0d5d31` | 112,708,600 and 397,534,392. |
| `linux-x64.tar.gz` | `493595c4caef6dfb5d20f187ae96f887188262a281b0db95bb794d1977ddaf02` | `08c37743b14eb0b1c0624be581fa50e5c88771ebce990576498baafd756f9379` | `4c00839cf46beb2b38ec310105f2d538f7f9321fe46c636299b74bcab94626b1` | 112,679,088 and 398,622,992. |
| `linux-arm64-musl.tar.gz` | `1d0bc41870ea7eab5cd1c0d499143fc6ee8a47bdfa59cad0daf467166c32a04f` | `c8fc9c46ab100d1d0a9bca9fc6e9b331a36eee6e29d969f609ac6a1a94a64d6d` | `36bd0de0054eb2deff83d62b883e342a443aa3a82d030ec80dc7f9554df2a8d1` | 105,127,128 and 380,261,080. |
| `linux-x64-musl.tar.gz` | `f57b8a21a9519f7864449f835a9d99dddebd630d94c352ebd23b946569f1a9b8` | `618ccaf1b50fe6a65be0cfb64534d8325ab8e891da1c8b21777ff84d257877db` | `731c86a34566a159eafcf612ecbf2263f70e46519919dd078a0b6fda0d0241a9` | 106,272,280 and 383,247,112. |

Item 3 defines `(*adapterCache).resolve(ctx context.Context, install bool) (adapterLaunch, error)` for items 4 and 5. Define `adapterLaunch` with `Program string`, `Args []string` excluding the program, `Version string`, `Members map[string][32]byte` for absolute paths and digests, and `ClaudeOverride string`. Only `DescribeHarness` installs. Use private staging with a 256-mebibyte, five-minute transfer budget. Verify the archive and the exact regular member names, sizes and digests. Atomically publish owner-controlled immutable entries. Record selected external executables by absolute path, version and digest and stage their verified closure privately. Item 4 checks the cache identities and bytes through launch, including any override. Missing, unsupported or changed inputs fail adapter missing. Preflight records host loader dependencies. (threat-r1 9)

Invoke the scripted agent as `scripted-agent <scenario-file>`. Its JavaScript Object Notation (JSON) `steps` supports `expect_method` with optional `expect_params`, `write_frame` with optional `reply_to_last_request=true`, `expect_response` for the prior outgoing request identifier and expected result, `wait_file`, `mark_file`, `spawn_child` and `exit`. An inert `--child` copy inherits the process group and records its identity. Item 3 writes the fixture format. Item 5 and Stack Checks consume it with local markers and planted values. (architect-r1 7)

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5AdapterPin` in `adapter_test.go` | A local injected artifact with expected hashes installs once on describe and launches a marker fixture. Bad archive, wrong member size, adapter or companion bytes, a changed selected runtime, incomplete installs and a cache identity change before launch leave the marker absent. A missing artifact on start never calls the installer. |
| `TestSprint5ScriptedAgent` in fixture `main_test.go` | Use anonymous pipes and a temporary script. Verify one prompt carrying the exact supplied text, two controlled output updates, a permission refusal round trip and a child marker. |

Risky for provenance. Independently bypass each hash check or permit fetching on start. The matching named fixture must fail.

**Item 4. Guard the adapter and recover earlier process groups**

This medium backend item uses `client/backend`. After 1 and parallel with 3 and 6. Covers guard and release for A5, A6, A9, A12, A14 and A21. Create `src/client/internal/runner/guard.go`, `src/client/internal/runner/guard_linux.go`, `src/client/internal/runner/guard_darwin.go`, `src/client/internal/runner/guard_journal.go` and `src/client/internal/runner/guard_test.go`. Change `src/client/cmd/lgtm-client/main.go`. Item 4 owns `startGuard(ctx context.Context, spec guardSpec) (*guardProcess, error)`, `(*guardProcess).Stop() error`, `(*guardProcess).GroupGone(context.Context) error` and `runner.GuardMain() int`. Items 5 and 7 use them. Its `guardSpec` contains `Helper string`, `Launch adapterLaunch`, `Directory *os.File`, `Env []string` and `JournalPath string`. Item 5 uses `Input io.WriteCloser` and `Output io.ReadCloser`. In the private helper, descriptors 3 and 4 carry control and status, 5 carries the held directory, 6 the journal lease, and 7 the validated launch record including supervisor or leader mode. Item 4 writes and reads that layout. Adapter input and output use standard streams. The command dispatches the private `agent-guard` role before enrollment or state-lock handling. It accepts a fixed inherited descriptor layout only, and validates the local handoff. The production parent starts its own absolute executable with this role. The adapter receives the search path, home folder, user, shell, language settings, terminal type, temporary folder and time zone from the service. Build the environment explicitly from `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LANGUAGE`, `LC_*`, `TERM`, `TMPDIR`, `TMP`, `TEMP` and `TZ` and the recipe's generated override when selected. Validate absolute search entries and drop unrelated environment. Keep adapter standard error out of the link and the service's structured logs. Send it to the null device.

Use one atomic current-format JSON journal record per start in private `runner/`. Keep `agent_id`, `start_id`, `run_id`, `phase`, `supervisor_pid`, `supervisor_start_time`, `guard_pid`, `group_id`, `guard_start_time`, `boot_identity`, `checkout_path`, `device`, `inode`, `unborn` and optional `first_commit` and release reason. Phases are pending launch, guarded, cleanup pending and refused. A description uses an ephemeral record with no lead report. Item 4 writes identity and exit proof. Item 7 reads recovery evidence and records exact-start refusal and pending release. A replacement client keeps the lease and refuses to dial until old groups are verified gone. Retain refusals for the enrolled state lifetime. (critic-r1 10) (logic-r1 10) (threat-r1 11)

The client records preparation and starts a supervisor outside the managed group. The supervisor starts the guard as its direct child and as the group leader. It persists the process identities under the inherited lease before it acknowledges the guard's permission to spawn. Only the client owns its control write end. The supervisor reacts to client closure, explicit stop, adapter exit reported by the guard, or guard exit. It sends termination to the group and escalates to a group kill after bounded grace. It retains authority through exit verification and writes the exit proof before reaping the leader. A recoverer reads that proof or waits for the authenticated supervisor holding the lease. It never signals a group using an unverified journal number. (threat-r1 1) (critic-r1 2) (logic-r1 2) (architect-r1 1)

- **Linux.** The supervisor observes the direct child with `waitid` and `WNOWAIT`. The unreaped leader pins its process identifier, which is also the managed group identifier. Signal the held group even after leader exit and use Linux process information to require zero live members before reaping. The Linux control kills the leader with adapter and child alive, then proves both gone before release or Hello and an unrelated identity untouched.
- **macOS.** The supervisor registers `kqueue` with `EVFILT_PROC` and `NOTE_EXIT` before opening the spawn gate. It observes exit without reaping its direct child. Darwin retains the unreaped process identifier and excludes a live process group identifier from allocation. Signal the held group and verify no live members with `unix.SysctlKinfoProcSlice` before reaping. Repeat the Linux controls on macOS.
- Neither kernel provides automatic group death if the independent supervisor is lost before the proof or a process changes groups. Keep absence unconfirmed and withhold release and replacement Hello whenever ownership or exit cannot be established. Record the residual beside issue 1671.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5GuardJournal` in `guard_test.go` | Inject native identity and hold the pre-spawn acknowledgement. Assert that no program runs before the synced guard record. Reopen a pending record, an exited group and an identity mismatch. Only proven absence can become cleanup pending. A second start with the refused exact key cannot spawn. |
| `TestSprint5GuardNative` in `guard_test.go` | Run the private guard and a local inert subprocess helper without a link. Re-execute the guard test binary for these controls so this item can run before the scripted-agent fixture lands. Use process markers for the guard, child and parent. Hold a child through adapter exit and prove pipe closure and explicit stop end the group. Kill the fixture parent before and after acknowledgement. Kill the guard first with adapter and child alive, then kill the fixture client before recovery. Verify full group death with the unreaped authority and no signal to a process in the reused-identity control. A simulated successful `Wait` by itself must leave the release observation absent. |

Risky for crash order. Signal only the adapter, spawn before the guard record, or substitute adapter wait for group proof independently. The child, handshake or absence case must fail.

**Item 5. Describe and configure one Agent Client Protocol session**

This medium backend item uses `client/backend`. After 3, 4 and 6's decoder interface. Parallel with 2. Covers session, permission and choices for A1, A3, A13 and A18. Create `src/client/internal/runner/acp.go`, `src/client/internal/runner/describe.go`, `src/client/internal/runner/acp_test.go` and `src/client/internal/runner/describe_test.go`.

Use version 1 over newline-delimited JSON Remote Procedure Call (JSON-RPC) 2.0 on standard input and output. Initialize and open one `session/new` with empty external tools and the held directory binding, then use `session/set_config_option` and the returned `configOptions`. Match session and request identifiers. Use `session/prompt` and `session/cancel`. There is one serialized wire writer. The reader delivers session updates and replies in receive order, while the caller learns when a complete prompt frame has been written. Advertise only implemented capabilities. Decline unsupported requests using fixed protocol errors and keep raw protocol errors and output out of logs. The internal boundaries are `openSession(ctx context.Context, process *guardProcess, directory *os.File) (*acpSession, error)`, `(*acpSession).configure(context.Context, *linkv1.StartAgent) (sessionChoices, error)` and `(*describer).Describe(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error)`. Item 5 defines these functions. Item 7 calls open and configure, and item 8 calls Describe with the command identifier and buffers the report before done. The reader consumes item 6's frame decoder. (architect-r1 7) (critic-r1 10) (logic-r1 10) (threat-r1 11)

Use descriptor-backed launch and an adapter recipe that keeps session and tool operations anchored to the same directory even if the saved name moves. If the recipe requires a path, bind it to the held directory and prove before sending the goal that the adapter and tools use that binding. A matching path precheck alone is insufficient. Verify this property for the actual recipe in adapter preflight, including after adapter launch and before session creation. An unproved or changed binding fails with FOLDER_CHANGED before goal delivery. (critic-r1 1)

Map `READ_ONLY`, `ASK_BEFORE_EVERY_CHANGE`, `EDIT_WITHOUT_ASKING`, `AUTOMATIC_REVIEW` and `FULL_ACCESS` of `PermissionLevel` to `plan`, `default`, `acceptEdits`, `auto` and `bypassPermissions` respectively. Set the mode before the goal, rechecking it after choice changes. Apply an explicit offered model and then an explicit effort for that model. An effort supplied without a model is for the session's default model. Server Agents validates explicit eligibility against the latest applied usable description at admission. The Runner rechecks the exact choices in the live session. A fresh unpublished description cannot veto a stored command. (critic-r1 9) (logic-r1 8) (threat-r1 8) Omitted choices stay at the session's defaults. Report the actual safe values. Refuse an unavailable specified choice with `AGENT_REPORT_REASON_CHOICE_REFUSED`, and a structured authentication refusal with `AGENT_REPORT_REASON_SIGNED_OUT`. Use the single process-to-goal budget of 120 seconds and the ordered startup failure path in item 7.

Describe with a separate disposable session under a guard and no prompt. Probe the offered modes, the default model's efforts, and the remaining models in adapter order. Use the model configuration result to inspect its efforts. Use a setup deadline bounded by the command and tear the group down before returning. Publish the screened result without a local description cache. The server clears selectability on an applied refusal or scan omission. Already admitted and untouched queued starts still revalidate live after restart. Keep the first occurrence of a safe identifier in each list. Omit opaque identifiers outside 1–128 bytes or containing a registered secret. Mask labels and adapter version before truncating at 128 bytes. Charge encoded `HarnessDescription` including its `cut` marker to 32,768 bytes. Item 8 independently checks the complete numbered event against 49,152 bytes. (threat-r1 8) Take fitting prefixes in order of recognized modes, default-model efforts, default model when known, then remaining models. Keep only the fitting effort prefix of an included model. Set `cut` for size omissions. Keep a representable signed-in base with mode `auto` usable when optional entries are cut. Report `HARNESS_DESCRIPTION_FAILURE_OTHER` for a signed-in description without a usable base or `auto`. Return signed-out with choices when the adapter provides them, and `HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT` when it provides no choices. Use the fixed adapter-missing and other failures for the remaining cases.

In `session/request_permission`, select the first `reject_once` option. Reply with the protocol's `cancelled` outcome if none exists, including pending requests retired by cancel. Send `ThreadOutput.note` with `OUTPUT_NOTE_KIND_PERMISSION_REFUSED` and the screened title as its optional subject. Reuse the same active session for another prompt after cancellation. Declare `initialize.clientCapabilities._meta.jetbrains.air` with version 1 and capability `sessionFailure`. In the matched terminal result, read `_meta.jetbrains.air.sessionFailure` before interpreting `stopReason: end_turn`. Only the pinned typed exhausted-usage shape, a terminal error with category `limit` and empty `actions`, gives NO_USAGE_LEFT. A limit with `new_session` or `retry` and other terminal errors give FAILED. A warning update does not settle a turn. Map the protocol authentication error to SIGNED_OUT. In the absence of a terminal failure, map `end_turn`, `cancelled` and `refusal` to FINISHED, CANCELLED and REFUSED. Ignore free-form failure text. Freeze the pinned response with both fields, plus the other-limit, warning and sign-in controls. (architect-r1 6)

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5Description` in `describe_test.go` | Use a scripted signed-in session, signed-out variants and a failed setup. Record every config request and prove that no prompt is written. Compare known default effort and model ordering, deduplication, unavailable identifiers, enough options to cross the 32,768-byte cap, cutoff flag, missing `auto` and the exact inner encoded bound and separate outer cap. |
| `TestSprint5SessionSetup` in `acp_test.go` | Record cwd, all five mode requests, chosen model and effort, the omitted defaults and the effort-only path. Hold an unpublished refusal and accept an already admitted explicit choice still offered live without a local cache. Refuse disappeared live choices and mismatched replies. Check the typed end_turn with a limit error, the generic token ceiling, a warning and a sign-in failure against their named outcomes. Require exact calls and no prompt before checkout binding and setup. |
| `TestSprint5PermissionRefusal` in `acp_test.go` | Send each kind of permission request in the active session. Observe the correlated protocol replies selecting `reject_once` or `cancelled` and one fixed note per request. Inject a display filter into this test and require the emitted subject to be the screened value. Item 6 independently proves actual secret masking. |

Risky for permission and sign-in. Separately allow a request, set mode too late, duplicate a choice, charge the wrapper to the inner limit, or omit the cut marker. Each matching case must fail.

**Item 6. Filter and bound the ordered output**

This medium backend item uses `client/backend`. Parallel with 1 and 3 after generation. Covers foundation R9 and output for A1, A2, A8, A13, A15 and A16. Create `src/client/internal/runner/acp_decode.go`, `src/client/internal/runner/output.go`, `src/client/internal/runner/output_test.go` and `src/client/internal/link/sprint5_filter_test.go`. Change `src/client/internal/link/filter.go`, `src/client/internal/app/outgoing.go`. Create `src/client/internal/app/sprint5_credentials_test.go` for the direct refresh test. Item 9 owns the live app composition and the active-revision fixtures.

Item 6 owns the common `OutgoingFilter` refresh and masking. Item 8 owns retained-row handling. Prime the filter before folder or harness work with machine key forms, connection tokens and readable sign-in values. Use the selected launch recipe's credential source. Retain prior spellings for the process lifetime. Distinguish normal keychain-only absence from an expected file error. On error, pause affected intake, numbering and handoff, and hold accepted bytes and suffix within credit until safe refresh. Independent screened reports can proceed when earlier output or replay numbers do not block them. Local teardown proceeds. Issue 1670 covers unreadable keychain values.

Item 6 defines `runner.TextStream` with `Push([]byte) string` and `Flush() string`, and `runner.OutputFilter` with `NewText func() runner.TextStream`, `Display func(string, int) string` and `SafeKey func(string) bool`. Item 7 accepts the filter and item 9 supplies it. Normalize zero and malformed display bytes to the Unicode replacement character. A timer holds incomplete Unicode Transformation Format in eight-bit units (UTF-8) and secret suffixes. True text completion finishes the stream. Refuse unsafe required keys, omit unsafe optional keys and strip remote credentials before screening. Final append rechecks the current registration. Rederive a pending piece on a new match without moving its committed offset. Numbered rows remain immutable.

Item 6 owns `acp_decode.go`. It supplies `readACPFrame(ctx context.Context, reader *bufio.Reader, sessionID string, sink acpFrameSink) error` to item 5's sole reader. Item 6 defines `acpFrameSink` as `Acquire(context.Context, int) error`, `Release(int)`, `Text([]byte) error` and `Record(json.RawMessage) error`. Item 5 dispatches the validated records and supplies the sink. The sink takes charged bytes synchronously and retains only bounded accepted data. Preflight requires the frame method, session identifier, update kind and text content type before the text payload. Verify each discriminator once. Skip irrelevant values incrementally within bounded depth. Reserve credit before reading or copying, including the decoder's maximum token lookahead, partial escapes, replacement characters and mask expansion. The total of charged buffers and reserved lookahead is at most 65,536 bytes per agent. Keep enough lookahead to finish an in-progress token. Release credit as bytes are durably committed or discarded under policy. (critic-r1 3) (logic-r1 9) (threat-r1 4) (architect-r1 7)

When classification cannot fit in the fixed budget, or the validated frame profile fails, stop parsing and signal confirmed teardown with OTHER. No unclassified text enters the sender. If a malformed ending follows a streamed prefix already accepted under the validated header, drain that screened prefix before teardown. Flush earlier text before publishing a later visible tool or note item. A timer leaves the secret suffix intact. A visible change of item kind is a text item boundary, so finish its remaining screened text before the next item. Acknowledgement wakes a reader waiting on ordinary output credit. Only process stop can bypass output order, and it does so for the local signal, with the release report still ordered.

Batch visible text every 300 milliseconds. A nonempty piece takes the longest fitting complete UTF-8 prefix within 16,384 bytes and the remaining 32,768-byte item budget. The next item has a new version 7 universally unique identifier (UUID) and offset zero. Offsets count committed filtered bytes. Update a tool on its existing item with rising revisions. Cap titles at 512 bytes with an ellipsis, and note subjects at 1,024 bytes. Map pending, in-progress, completed and failed directly, and cancelled to failed. Omit unknown tool status with a fixed diagnostic. Drop thoughts and plans. One ordered sender drains accepted output before end. Process death can lose unnumbered text.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5OutputLimits` in `output_test.go` | Use a deterministic timer, a single large update, escaped text, split multi-byte characters, a zero and malformed bytes. Check multiple visible flushes, exact filtered concatenation and offsets, character rollover, 16,384 and 32,768 boundaries, one tool ellipsis, monotone revisions and a bounded permission note. Feed raw frames with metadata after over-budget text, a large skipped field and an invalid suffix after accepted text. Check bounded rejection and teardown, maximum transient credit, and a safe text flush before a later tool item. A valid larger stream resumes on acknowledgement and drains exactly. |
| `TestSprint5OutgoingSecrets` in `sprint5_filter_test.go` | Put a planted connection value across two reads and a timer flush. Plant credentials in a title, label, note, version, session identifier, path and remote. Capture events, retained bytes and fixed diagnostics. Require unchanged safe keys, omitted or refused unsafe keys, exact accepted text and no secret anywhere. |
| `TestSprint5CredentialRefresh` in `sprint5_credentials_test.go` | Change a fixture sign-in file while an agent's filter holds a tail. Keep old spellings masked. Make the expected file unavailable while a prefix and a tail are held. Observe no affected event, stop the group independently, then restore the file and verify exact screened recovery before release. Use a separate macOS-style absent-source case and ensure safe output can still pass. |
| `TestSprint5FullBuffer` in `output_test.go` | With a small fake durable sink, deliver StopAgent immediately before blocking receipt of space and disconnect. Measure the read barrier and pending byte high-water, observe group shutdown independently, then grant room and compare exact accepted Unicode text across an item rollover before `AgentEnded`. A heartbeat and acknowledgement control run while sending is blocked. |

Risky for secrets and order. Independently flush a secret suffix, count pre-filter bytes, exceed the budget, accept unknown tool status, or block stop on space. The matching cases must fail. Item 9 proves durable replay.

**Item 7. Start a lead, run one turn and confirm teardown**

This medium backend item uses `client/backend`. After 1, 4, 5 and 6. Parallel with 2. Covers agent actions and release for A1–A6, A9–A13, A15–A17, A19 and A21. Create `src/client/internal/runner/runner.go`, `src/client/internal/runner/turn.go`, `src/client/internal/runner/runner_test.go` and `src/client/internal/runner/turn_test.go`.

`runner.New(ctx context.Context, opts runner.Options) (*runner.Runner, error)` takes a process context, state directory, allowed environment, configured limit, checkout and launch dependencies, `runner.OutputFilter`, `RunID string` and a durable emitter. Provide `(*Runner).Recover(ctx context.Context) error` and `(*Runner).Shutdown(ctx context.Context) error`. Recovery verifies prior groups before dial and leaves pending reports for the ordered sender. Shutdown stops every group, even when the report buffer is full. It joins the process and sender workers before closing the store, with uncommitted release evidence recoverable. Item 7 defines `runner.Runtime` with `RunID string` and `Emit func(context.Context, *linkv1.Event) (uint64, error)`. Item 9 populates it and item 7's `Options.Emit` uses the same signature. Item 7 defines `(*Runner).Admit(cmd *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error)` for item 8. It also defines `(*Runner).WithInventory(commit func(*linkv1.AgentStarts) error) error` and `(*Runner).CommitRelease(event *linkv1.Event, commit func() (uint64, error)) (uint64, error)` for item 9. These last methods share lifecycle ownership and make one nonblocking append under it. An append failure keeps the claim. Item 9 owns the outside lock order. (architect-r1 4, 7) (critic-r1 10) (logic-r1 10) (threat-r1 11)

The action methods used by admission are `(*Runner).Start(context.Context, string, *linkv1.StartAgent, func() bool) (linkv1.CommandOutcome, error)`. Its string is `Command.id` and its final function checks the snapshotted server clock immediately before the first side effect. `(*Runner).Prompt(context.Context, *linkv1.Prompt, func() bool) (linkv1.CommandOutcome, error)`, `(*Runner).Cancel(context.Context, *linkv1.CancelTurn, func() bool) (linkv1.CommandOutcome, error)` and `(*Runner).Stop(context.Context, *linkv1.StopAgent, func() bool) (linkv1.CommandOutcome, error)` use the same expiry seam. Item 8 dispatches them in admitted order and gives each execution a process context, so an outage keeps living sessions.

Admission marks an exact agent/start in preparation synchronously, before the link dispatches its next command. The per-agent controller owns start, prompt, current turn, last known terminal turn and teardown. Ordinary start and prompt work keeps arrival order. Stop and exact cancellation can signal immediately without waiting for a blocked protocol read or sender. Reserve spawn, lookup and durable refusal in the same per-start exclusion. The agent limit includes preparing and undelivered cleanup. No two live or preparing starts for one agent are exposed. A newly expired admission with no side effect returns EXPIRED without a report and leaves no local process. The existing server hold remains until matching release or machine removal. A fresh exact stop still records refusal and emits matching cleanup. (architect-r1 5) A previous or concurrent exact-start hold still needs its own cleanup evidence. Decline a wrong harness or malformed correlation through the link validation rules. A pre-spawn error yields a fixed `AgentStartFailed` only after the exclusion and durable refusal. A held startup failure joins or cancels the spawn and verifies group exit before that report. For a stop that wins during preparation, buffer `AgentEnded(STOPPED)` as the confirmation, finish stop after it, and fail the unfinished start if it never wrote its goal.

| Command or transition | Local evidence before result |
|---|---|
| Start with goal written | Check the pinned checkout and cache. Open one guarded session with the requested mode and choices. Arm turn 1 at start admission so exact control can find it during setup. On a successful full write, buffer `AgentStarted` with the exact run and safe session identifier before any first-turn output or terminal event. Done waits for `AgentStarted`, with no wait for the ACP prompt reply. |
| Start that cannot write a goal | On failure, stop the group and buffer the verified fixed `AgentStartFailed`. This includes uncertain partial startup writes. Fail the start. An exact cancellation that wins before any goal byte withholds the goal even during setup. The frozen completion predicate forbids both a done start and `AgentStarted` without a written goal. The report and receipt sequence for keeping that session is pending the contract clarification in the fold result. |
| Prompt | Accept the exact start and a new turn only when locally idle. A full frame write is done. A definite pre-write failure with no side effect is failed. If the write might be partial, end the unusable session and buffer `AgentEnded(OTHER)` before returning done. |
| Cancel before write | For an already started lead, the exact turn becomes cancelled and writes no prompt bytes. Buffer its `TurnEnded` before completing cancel. |
| Cancel during a written turn | Give exact-turn control ten seconds from admission to acquire the writer and complete cancellation, including during a partial prompt. Cancel wins before the first byte or follows the complete frame. If writer delivery stays uncertain at expiry, confirm teardown with OTHER. After the cancel frame is written, return done and give the exact turn the design's ten wall-clock seconds. A terminal reply already observed at the deadline wins. If none was observed, end the group and drain accepted output before `AgentEnded(CANCEL_IGNORED)`. The clock can expire while output prevents reading. The owner choice is recorded in the fold result. Fence timers against successor turns. (logic-r1 3) |
| Cancel after a turn | If it names the last known terminal turn with no successor, resend the exact `TurnEnded` before done. A target older than a known successor leaves the successor untouched. If there is a matching live start but neither cancellable target nor known end nor known successor, confirm teardown with `AgentEnded(OTHER)`. |
| Stop or natural exit | Signal the group at once, independently of the output sender. Exclude pre-launch work, verify full group exit, persist refusal for the exact start, drain accepted output, then buffer `AgentEnded`. Stop is done only after that report. A new stop for an already refused or unknown start rechecks absence and can report cleanup again. A stop for a different start does not signal the known live group for the same agent. |

Agent reports carry the original run that produced evidence, including buffered replay and known earlier cleanup. A cleanup for an unknown start with no known run uses the reporting run in `AgentEnded.run_id`. It carries no `AgentStarted`, and the server uses it solely as matching release evidence. Keep the producer run in the durable cleanup record when known. Add the sealed first commit to either release event only under item 1's evidence rule. Keep the release evidence available for a repeated fresh stop after a restore discarded the earlier event. Retire claims only once the matching cleanup event has an assigned durable number.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5FastStart` in `runner_test.go` | Have a scripted process answer and end immediately while the test blocks numbering `AgentStarted`. See no output or terminal report overtake it. The result cannot finish before that number. Verify exact original goal, one session, and a second exact prompt without starting again. |
| `TestSprint5TurnCancellation` in `turn_test.go` | Gate an unwritten prompt on an established lead and require zero writes and matching cancelled evidence. Separately gate the initial goal at setup and at the first byte. Require no goal bytes and no false start completion pending the contract seam. Cancel a written turn and prove the next prompt uses the same session. Interleave a stale turn cancellation with a successor. Request fresh cancellation for an already finished exact turn and get its terminal report again. Exercise missing evidence and a cancellation ignored for ten seconds with the fake clock, plus partial prompt-write failure with done after teardown. Block a partial prompt in the input pipe, deliver exact cancel, and prove bounded writer acquisition, group exit and a timer that cannot affect a successor. |
| `TestSprint5StopBeforeSpawn` in `runner_test.go` | Pause startup before launch, stop the exact start, reopen the journal and replay that start. Observe no adapter process. In a separate startup-failure case hold the child alive and observe no release event or matching result until exit. A different checkout can run while the first is paused. |
| `TestSprint5UnbornRelease` in `runner_test.go` | Start a real unborn checkout, commit once through the fixture, and verify the unchanged hold until buffered cleanup with first_commit. Use that evidence as the expected commit for a second lead. A missed or changed checkout yields no first-commit evidence. |

Risky for turn and release order. Mutate start/output order, delay its receipt to turn end, write a withheld prompt, target a successor, publish before group exit, or omit the first commit. Independently require the matching case to fail.

**Design artifact.** Text brief is the design and contract fold. No screen changes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| The chosen native distribution cannot use the service user's sign-in. | High | Run the preflight before implementation. Accept only a host-proven standalone or locked package recipe. |
| A lead or child survives a process exit while its checkout is reported free. | High | Gate spawn on durable identity and require group absence, durable refusal and report commit before local release. |
| A full buffer stalls the link or lets a secret or a partial character pass. | High | Use shared filter credit, final pre-number screening, bounded rereads and a separate process stop lane. |
| A delayed control affects a successor turn. | High | Correlate the exact start and turn, prove the write boundary and retain only the last terminal evidence for recovery. |

**Verify.** For direct filter, parser and journal fixtures run `go test -race ./src/client/internal/{runner,link,app} -run '^TestSprint5(GuardJournal|OutputLimits|OutgoingSecrets|CredentialRefresh)$' -count=1 -v`. For subprocess, signal and scratch-repository fixtures run `go test -race ./src/client/internal/runner ./src/client/clienttest/testdata/scripted-agent -run '^TestSprint5(AdapterPin|ScriptedAgent|GuardNative|Description|SessionSetup|PermissionRefusal|FullBuffer|FastStart|TurnCancellation|StopBeforeSpawn|UnbornRelease)$' -count=1 -v`. Workers can run the second selector when the needed native capabilities are available. Otherwise the orchestrator runs the whole selector on the two native hosts. Require a named pass for each selected test. Use a scratch home, fixture-only harness lookup, local Git, planted credentials and no provider access in automated gates. (architect-r1 8) (critic-r1 11) (logic-r1 11) (threat-r1 10)

**Rollout detail for steps 1 and 2.** Use `go build -o "$SCRIPTED_AGENT" ./src/client/clienttest/testdata/scripted-agent` to prepare the offline stand-in. `SCRIPTED_AGENT` names a disposable absolute output path supplied by the caller. This can run on a worker or either host.

**WS-3. The client reports current starts after reconnecting**

The link keeps receipts and dispatch independent of the sender. Only a freshly numbered inventory describes current held starts.

**Done when**

| Item | Criterion | Observed by |
|---|---|---|
| 8 | The six commands enforce exact correlation, expiry and durable results. Expiry before publication leaves no named child. Busy background work cannot cut off a stop. Each required report is numbered before its result. A retry neither reruns work nor changes the stored watermark. | `TestSprint5DispatchReceipts` and `TestSprint5ReportShapes`. |
| 9 | A usable approved Welcome yields one fresh inventory beyond the retained suffix. No fresh runner report is numbered between the Hello sample and reconciliation. A retired unnumbered snapshot is discarded. A replacement Hello follows earlier group exit. | `TestSprint5FreshInventory`, `TestSprint5InventoryReplacement`, `TestSprint5InventoryPhases`, `TestSprint5InventoryReplayOutput`, `TestSprint5NativeRecoveryBeforeDial` and `TestSprint5RemovedStopsRunner`. |

**Tasks**

| Item | Task | Anchor |
|---|---|---|
| 8 | Dispatch new commands through the receipt owner and size the new reports before append. | `link/commands.go` at `commandHandler.handle`, `finishCommand` and `reply`. `link/outbox.go` at `appendFilteredReport` and `appendAtNext`. `link/replay.go` at `isUnnumberedReport` and `screenReplay`. New `link/runner_commands.go` follows `folder_command.go` at `startFolder` and `finishFolder`. |
| 9 | Compose the process-lifetime runner, send fresh inventory and update the live fixture revision. | `link/session.go` at `Run`, `clientRun.attempt`, `reconcileWelcome`, `watchOutage` and `liveSession.serve`. `link/report.go` at `reporter.captureFacts`. `link/conn.go` at `linkRevision`. `app/client.go` at `Run`. `clienttest/clienttest.go` at `Options` and `Run`. New `link/sprint5_inventory.go` follows `report.go` at `reporter.publish` and the stream-local fresh-report closure. |

**Item 8. Dispatch revision 3 actions and validate their events**

This medium backend item uses `client/backend`. After 2, 5, 6 and 7. Foundation R2, R6, R9 and R10. Covers revision, results and budgets for A1–A7, A10–A12, A15–A18 and H5. Change `src/client/internal/link/commands.go`, `outbox.go`, `replay.go` and `session.go` in the same directory. Create `src/client/internal/link/runner_commands.go`, `sprint5_dispatch_test.go`, `sprint5_report_test.go` and `sprint5_numbering_test.go` there. Item 8 lands the handshake fence in `session.go` before item 9 composes the runner. Item 8 owns H1, H6, H8 and H10 for these changes.

Admit the six frozen actions through `Store.begin` and `Store.finish`. Validate active approval, envelope, shape, expiry, safe exact keys and all frozen field limits. Keep goal and prompt exact for the harness and out of reports and logs. A valid start with unsafe checkout uses the fixed folder-change path. Check the conservative clock again before the first effect. Supply item 2's `CanPublish`. Map `ErrRepositoryExpired` to EXPIRED with no report. A verified creation or fixed refusal has `RepositoryMade` before DONE. Ambiguous publication saves FAILED without a report or stream close if the store is healthy. An uncommittable receipt prevents a result. Bound description by expiry. (critic-r1 8) (architect-r1 5)

Keep dispatch bounded. Existing receipts and equal or newer attempts win over new expiry and capacity checks. Older attempts cannot replace the reply target. Hold the filter and store locks only for screening and receipt work. Release both before calling item 7's `Admit` synchronously. Use one slot each for creation and description and coalesce attempts by command identifier. An unexpired fresh excess background command saves and replies FAILED without a report or stream close. A fresh expired command replies EXPIRED. Runner handles per-agent admission and exact-turn controls independently of background and output slots. Bound outstanding work by the stream permits and local held-start limit. Finish through the existing owner without waiting for output on the receive lane. Preserve the 32-event acknowledgement ceiling. (logic-r1 6) (threat-r1 2) (critic-r1 6)

Process output and required action reports use the existing filtered append. Validate `AgentStarted`, `AgentStartFailed`, `ThreadOutput`, `TurnEnded`, `AgentEnded`, `HarnessDescribed`, `RepositoryMade` and `AgentStarts` using their actual oneofs and field limits. Require exact and safe canonical identities, valid time and enum fields, matching thread kinds, nonempty text and valid offsets, valid cleanup reason subsets, and sorted unique inventories with a maximum of 64. Reject unknown fields in handled arms. Check each candidate's full 49,152-byte event size using its proposed number, and the 65,536-byte outer cap on and off the wire. A rejected candidate occupies no number. Preserve same-run byte-identical replay and current-format History behavior. Carry no old-format migration.

Item 8 owns `(*clientRun).tryAppendEvent(ctx context.Context, event *linkv1.Event) (uint64, error)` and the runner numbering gate. Item 9 calls it through the gate. Before sampling Hello, retire the prior generation and fence runner appends under the gate. Compare Welcome against the sampled bounds and preserve the existing History reconciliation and first-frame rules. Accepted text and teardown evidence stay unnumbered under their existing bounds, with claims intact. Release the fence after durable reconciliation or a failed attempt. An attempt never waits for space. Preserve the handling of older scan and Facts captures and all frozen History assertions. (logic-r1 1) (threat-r1 3)

Enable recovery numbering only after sealing inherited receipts at the old run boundary. On the first usable Welcome use the existing seal or atomic higher-mark adoption. If the first attempt fails retryably and recovery work needs to number, validate retained history and seal at the old boundary before append. A terminal fault keeps pending proof on disk. Current-run appends cannot widen an inherited interrupted receipt's watermark. (logic-r1 1)

For an eligible append, get the broadcast channel before attempting the nonblocking append. Durable acknowledgement or adoption closes and replaces it. Wake and recheck the predicate. The caller also wakes on generation retirement or cancellation. No wait for space holds a lock. `Store.finish` stamps the then-current global number only after any required durable report. Replays use the saved watermark. (logic-r1 5) (critic-r1 6)

Separate structural validation from current filtering at retained handoff. A transient refresh failure pauses affected handoff at the same number. Preserve any committed row that newly matches a credential, with a fixed screening diagnostic. Do not send, renumber or skip it. Only safe screening or the server's authoritative mark covering it can unblock the cursor. Wait on refresh or retry with existing reconnect backoff. Structurally validate required retained rows before deletion on adoption. Covered screened rows require no handoff. Structural damage remains terminal with the existing diagnostic and unchanged file. Place longer-term progress for a permanently blocked retained row on the security list. Group termination and durable refusal remain independent of the link. (critic-r1 4) (architect-r1 3) (logic-r1 7) (threat-r1 6)

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5DispatchReceipts` in `sprint5_dispatch_test.go` | Use an injected stream owner and worker barriers. Dispatch each action, retry it during work and after finish, and compare accepted attempts and exact saved watermarks after unrelated reports. Check waiting, expired, wrong-scope and healthy-store ambiguous creation. Saturate both background slots, send an excess command of each kind before stop, and observe FAILED twice, prompt stop and acknowledgement progress on the same stream. Force a crash boundary after a report before finishing. Reopen the current store and observe the interrupted receipt with no second execution. The existing handler answers unsupported for a new valid action. |
| `TestSprint5ReportShapes` in `sprint5_report_test.go` | Encode the eight healthy reports, checking kinds, exact required identifiers, enum subsets, safe optionals, sorted empty and full inventories, mismatched parts, oversize commands and events, and the unconsumed number after refusal. Seed a healthy numbered row, then inject an unavailable refresh and a later credential match. Require no transmission, mutation or corruption classification. Recover with the same number after safe refresh, or with the authoritative mark covering the blocked row. An actual invalid row still stops before any adoption write. Use the contract's values rather than its implementation for expected lengths. |
| `TestSprint5HelloNumberingFence` in `sprint5_numbering_test.go` | Hold Hello at N and queue text and release. Use Welcome N+1 and then a separate mark above N+1. Both candidates receive numbers only after reconciliation and above the mark. Lose Welcome and observe append after the failed attempt. Keep the inherited receipt at the old boundary. A previous numbered inventory is at or below the next advertised last number. |
| `TestSprint5SpaceNotification` in `sprint5_numbering_test.go` | Free room between append refusal and wait, once by acknowledgement and once by adoption. A waiting release retries without another signal. Item 9 repeats for inventory. |

Risky for ordering and durable receipts. Independently finish too early, change a replay watermark, rerun an inherited receipt, number before size validation or during Hello, or subscribe too late. Require the named test to fail.

**Item 9. Compose the runner and publish one inventory on an approved stream**

This medium backend item uses `client/backend`. After 7 and 8. Covers revision, inventory and removal for A8–A12, A14–A17, A19, A21, H1, H2, H5–H10 and H13. Create `src/client/internal/link/sprint5_inventory.go`, `src/client/internal/link/sprint5_inventory_test.go`, `src/client/internal/app/sprint5_runner_test.go` and `src/client/cmd/lgtm-client/sprint5_guard_test.go`. Change `src/client/internal/link/session.go`, `src/client/internal/link/report.go`, `src/client/internal/link/conn.go`, `src/client/internal/link/conn_test.go`, `src/client/internal/link/revision_two_session_test.go`, `src/client/internal/link/revision_two_recovery_test.go`, `src/client/internal/link/history_session_test.go`, `src/client/internal/link/session_test.go`, `src/client/internal/app/client.go`, `src/client/internal/app/client_test.go`, `src/client/internal/app/outgoing_test.go`, `src/client/internal/app/outgoing_direct_test.go`, `src/client/internal/app/revision_two_process_test.go`, `src/client/clienttest/clienttest.go`, `src/client/clienttest/clienttest_test.go`, `src/client/cmd/lgtm-client/main.go` and `src/client/cmd/lgtm-client/link_test.go`. Item 4 finishes `main.go` and item 8 finishes the numbering fence in `session.go` first. Run the inventory and composition tests before the integrated revision flip. **UNREVIEWED MECHANISM.** The nine-unit cut puts shared interfaces in writer units and removes the duplicate choice state. Preflight selects one recipe and the orchestrator owns the integrated flip. (architect-r1 7) (critic-r1 10) (logic-r1 10) (threat-r1 11)

Set `linkRevision` to 3. Update active revision-named fixtures including `TestRevisionTwoRunAnnouncement` and `TestRevisionTwoExecutableStop` while preserving signed `link_revision_mismatch` and historical controls. In `TestRevisionTwoTerminalHistory` subtest `late scan cannot settle after recovery`, acknowledge the three actual startup numbers. Arm corruption only for the selected outage append and derive the peer mark from that number. Keep all no-late-write and unchanged-history assertions. (critic-r1 7)

Item 9 owns `link.RunOptions.NewRunner func(context.Context, runner.Runtime) (*runner.Runner, error)`. The app supplies the single filter and environment from `app.Options.Getenv`. Construct after the store and run boundary are known. Call `Recover` before dial and leave earlier teardown candidates pending under item 8's gate. Reconnect retains the process run and live leads. Verified removal, stop, restart and fatal faults stop the Runner and descriptions before close. Keep the state lock until group exit. Preserve pending evidence if append fails.

Prepare the missing default repositories directory as a private direct child of the state root. Use cleaned path equality with the effective setting, so an explicit setting equal to the default gets the same treatment. Other configured roots must already exist. (critic-r1 8) Canonicalize the usable configured root with `folders.OpenRepositoryRoot`. Do this off the stream owner. In `reporter.captureFacts` publish it as `Facts.repository_root` when safe. Keep the existing display workspace independent. `MakeRepository` uses the same configured root and a final expected-root check. Route the private `folder-init` role from `runContext` to `folders.InitRepositoryMain` and give `folders.RunRepositoryInit` the same absolute client helper as the guard.

After reconciliation on an approved stream, deliver Facts, HarnessesFound and AgentStarts in that order after retained replay. A waiting stream does this on approval. Ordinary reports may interleave. Check approved generation at numbering. On withdrawal discard an unnumbered snapshot and recapture on restored approval. If the stream already numbered a snapshot, replace the stream before new approved work. Numbered rows remain replayable. The fresh number exceeds both announced and Welcome marks. (architect-r1 4) (critic-r1 6)

Acquire the numbering gate, lifecycle lock, filter and store in that order. Refresh external input before these locks. `WithInventory` captures and tries one nonblocking append under lifecycle ownership. `CommitRelease` appends and retires the claim under the same lock. If release commits first, inventory omits the claim. If inventory commits first, it includes the claim. Unlock on full or fenced, and retry with a new snapshot after space or reconciliation changes. Once eligible, fresh inventory takes the next room after the two fresh machine reports, ahead of ordinary appends. Preparation and pending cleanup count against the 64-entry cap. Sort by start, retain the saved producer and check liveness across the managed group. No wait or test callback holds these locks. (architect-r1 4) (critic-r1 6) (logic-r1 5) (threat-r1 2)

Item 9 defines `app.Options.Runner *RunnerFixture` and `clienttest.Options.Runner *clienttest.RunnerFixture`. The clienttest type aliases the app type. Define `RunnerFixture` with `HelperExecutable string`, `AdapterPath string`, `AdapterSHA256 [32]byte`, `ScriptDirectory string`, `SignInPath string`, `BufferBytes int` and `Checkpoint func(context.Context, string, string, string, uint64) error`. Here `SHA256` names the Secure Hash Algorithm digest. The fixture supplies the built client for private helpers, the scripted executable and required digest, and scratch inputs. Item 9 uses ordinary verification and supervision. The fixture outbox cap must allow the largest single event in the scenario. A nil fixture uses normal settings. Stack Checks supplies `describe.json` for descriptions and `<start-id>.json` for starts before spawn. Stack uses the unchanged test entry points and `clienttest.Options.AfterHistoryAdoption func(context.Context)`. Production has no fixture flag. (architect-r1 7) (critic-r1 10)

| Fixture checkpoint | Placement and numeric observation |
|---|---|
| `before-first-dial` | Guard recovery is complete. Agent and start are empty, and the number is zero. |
| `before-guard-spawn`, `after-guard-spawn` | Immediately before launch and after durable spawn acknowledgement. The number is zero. |
| `after-agent-started-buffered` | The start is durable before the receipt finishes. The number is its event number. |
| `before-prompt-write` | No prompt bytes have been written. The number is the turn. |
| `before-startup-teardown`, `before-release-buffered` | Startup failed with the child still held, or the full group is gone before release append, respectively. The number is zero. |
| `after-repository-created` | Publication has occurred before the report. Agent and start are empty, and the number is zero. |
| `output-backpressured`, `output-accepted` | Waiting for credit or cumulative accepted bytes, respectively. Backpressure carries zero. |

The callback receives context, checkpoint, agent, start and number. A callback error interrupts its fixture path.

| Tests written first | Assertion and red observation |
|---|---|
| `TestSprint5FreshInventory` in `sprint5_inventory_test.go` | Drive the stream owner with synthetic frames. Seed old events and a stale inventory, adopt the mark, then compare replay and the single fresh sorted inventory number. Include a zero-entry approved start, waiting-to-approval, higher mark and old-server replay. Acknowledge actual startup numbers in the declared order. Verify no frame after a lost Welcome, one fresh inventory on replacement, and Facts root presence and omission. |
| `TestSprint5InventoryReplacement` in `sprint5_inventory_test.go` | Block append with a full outbox, replace the stream, then make room. Observe the unnumbered old snapshot absent, and separately observe a previously numbered one replayed before new inventory. Free space between append refusal and wait by acknowledgement or adoption. Race stop admission and inventory append while acknowledgements progress. Withdraw and restore approval before numbering and require one fresh snapshot. Show that a steady writer cannot indefinitely overtake inventory. |
| `TestSprint5InventoryPhases` in `sprint5_inventory_test.go` | Hold preparation, guarded startup and teardown with an exited adapter and a living child. Reconnect at each phase. Verify the matching entries, run, group-alive bit and sorted order, then verify claim presence when inventory commits before release and absence when release commits first. Withhold two different starts and verify the complete list. |
| `TestSprint5InventoryReplayOutput` and `TestSprint5RemovedStopsRunner` in `sprint5_runner_test.go` | Use a signed fixture peer and real client on a native host. Hold an acknowledgement, fill the small fixture store and deliver stop before breaking the stream. Assert group exit, exact staged text and offsets before end on reconnect, old and new inventory order, and receipt watermark. In the removal case keep a real child while disconnected and end it after the first signed removal response. A baseline client cannot start the scripted lead. |
| `TestSprint5NativeRecoveryBeforeDial` and `TestSprint5OpenedDirectoryLaunch` in `sprint5_guard_test.go` | Kill the client fixture while the child lives, before `AgentStarted`, and just after numbering it. At the next Hello barrier confirm group absence, durable refusal and matching cleanup. Compare a waiter whose start was not sent and can still start once. Pause after adapter launch and before session creation. Substitute a same-commit checkout at the saved name. Require either the held directory marker or FOLDER_CHANGED before any goal. The replacement never receives a marker and the unchanged control receives one goal. On both native hosts include guard-first exit before replacement Hello. |

Risky for approval, history and ordering. Independently snapshot too early, keep a retired snapshot, omit preparation or cleanup, count only the adapter, dial before recovery, or leave a child on removal. Require the named test to fail.

**Design artifact.** Text brief is the agent and History designs. No screen changes.

**Risks**

| Risk | Severity | Mitigation |
|---|---|---|
| A lost Welcome or older inventory opens the start gate. | High | Fence by stream generation and order above both marks. Keep numbered replay distinct from fresh capture. |
| Blocked output delays acknowledgements or results. | High | Dispatch async work, signal space independently, and keep the existing receive and send owner loops. |
| A compatibility fixture masks a live regression after cutover. | Medium | Switch current fixtures together and independently probe the signed revision 2 refusal. Keep current-format restore proofs. |

**Verify.** Run `go test -race ./src/client/internal/link -run '^TestSprint5(DispatchReceipts|ReportShapes|HelloNumberingFence|SpaceNotification|FreshInventory|InventoryReplacement|InventoryPhases)$' -count=1 -v` with an injected owner and synthetic frames. Use the host if a disposable Store or loopback fixture cannot open. The full host client gate includes the active terminal-history subtest. The orchestrator runs `go test -race ./src/client/... -count=1 -v` on native Linux and macOS using disposable state with an accepted ownership chain. Require named passes for every applicable native acceptance case and no skip for an applicable case. The recursive pattern skips testdata. Run `go test -race ./src/client/clienttest/testdata/scripted-agent -count=1 -v` explicitly. Use the subprocess capability condition for this command. Host fallback includes `TestCheckoutSnapshot` and active peers. Run `deploy/test/with-postgres.sh -- go test -race ./src/linktest -count=2 -v` on the host with PostgreSQL. Stack Checks and the owner run their assigned observations.

**Rollout detail for steps 3 and 4.** The host verifies both revision fields are 3 and the older peer receives the current signed refusal. Export `LGTM_LINK_BASE` from `.foundry/go-rewrite/link-base.txt` after reviewed Contract integration. Run `deploy/test/with-postgres.sh -- bash scripts/check-go.sh` and record the exact commit and native and paired evidence. Run `node scripts/check-private.mjs` and apply its rules directly to the new documents. (architect-r1 8) (critic-r1 11)

**Post-build checks**

| Scenario | Expected observation and owner |
|---|---|
| On both hosts kill the scripted client at lease, spawn, first goal, start number and release append. Separately kill the guard first. | The group is gone before replacement Hello or release and the exact start cannot rerun. An unrelated identity is untouched. Runner records local proof and Stack Checks observes applied release. |
| Substitute a same-commit checkout between adapter launch and session creation. In a separate creation move the root during Git staging. | The substitute receives no goal or marker. The unchanged control succeeds once. A known prepublication move leaves no new name. Death after verified publication yields unknown and leaves a folder that can be attached. Runner and Stack Checks own the observations. |
| Hold acknowledgements during occupied dispatch, inventory replacement and release, then free space. Restore the server to before a held start. | Stop signals while output is full. Exact accepted Unicode drains before cleanup. Only current inventory opens readiness. Unknown cleanup holds through confirmation. Stack Checks and both Links compare applied records. |
| Plant values across text, titles, timer boundaries, refresh failure through stop and a row numbered before registration. | No newly unsafe row is sent. It stays immutable. The diagnostic distinguishes screening from damage. Safe refresh allows accepted text to drain before release. Link and Stack Checks inspect the trace, stored items and logs. |
| Hold an unpublished description. Try a live choice that is present and one that disappeared. Withhold a later prompt and send the next in the same session. | Items 5 and 7 give the corresponding outcomes. Runner, Server Agents and Stack Checks compare receipts and applied lead state. The initial-goal extension remains with the contract clarification. |
| Run the offline host selectors with a changed adapter companion or selected runtime. | Changed files never reach the execution marker. Scripted fixture runs use scratch credentials. End-to-end transport and deployed state permissions remain Stack Checks observations. |

**Open design questions**

| Question | Disposition |
|---|---|
| Can the pinned recipe use the native service sign-in and held checkout? | Adapter preflight answers for each target. |
| What if the server waits for a lost event? | History governs saved results. The parts apply deferred effects after fresh inventory. |
| Can a message steer a running turn? | Sprint 6 decides. |
| Does harness sandboxing apply through the protocol? | The tools-secrets design decides. |
| Can the client detect a same-path, same-commit replacement before open? | Issue 1718 records the gap. |
| Do restored Sprint 5 commands appear in the bell? | Build the proposed local placements. The machine list keeps scan and restart. |

</details>

<details><summary><b>Traceability (gate 4)</b></summary>

The source universe is the task and common planner brief, foundation decisions D1–D23 and rules R1–R11, the two Sprint 5 designs, the contract fold, the third fit and logic reviews, Phase 4 of the build loop, issues 1632–1635, 1670–1671, 1701, 1702 point 1 and 1718, and decisions 1–29. The tables map each source and identify the complete check owner. Foundation C1–C13 remain wave 1.

| Source item | Workstream | Coverage |
|---|---|---|
| Task, scope and common planner brief. | WS-1, WS-2, WS-3 | Use the authorized client folders, frozen tests and assigned host integration. |
| Foundation D1–D8, D19 and R1–R3, R6, R8–R11. | WS-1, WS-2, WS-3 | Preserve the Go, transport, linked command, filtering and test rules. Steering belongs to Sprint 6. |
| Foundation D9–D18, D20–D23 and R4, R5, R7. | WS-1, WS-2, WS-3 | Preserve existing signing and transport. Server state, vault, memory, preview, relocation and investigation sit outside this slice. |
| Shared identifiers, run boundary and clocks. | WS-3 | Keep exact correlation, saved results and conservative expiry. |
| Shared sizes, single filter and output. | WS-2, WS-3 | Items 6 and 8 own bounded screened numbering and replay. |
| Folder hold, command outcomes, agent reports and inventory. | WS-1, WS-2, WS-3 | Items 1, 2, 4 and 7–9 supply the client evidence. |
| Runner, adapter, choices and permissions. | WS-2 | Items 3–7 own verified launch, live setup and ordered reports. |
| Website, refusals and server records. | WS-3 | Neighboring plans apply and display the exact frozen client evidence. |
| History and Sprint 5 restore decisions. | WS-3 | Keep current-format repair and receipts. Server applies deferred effects and Website renders the agreed local records. |
| Third fit and logic review closing lists. | WS-1, WS-2, WS-3 | Prove native recipe, byte and Unicode boundaries, unborn identity and backpressure. Neighboring plans own watch, rollback, lost create reply and send-permit observations. |
| Contract fold. | WS-1, WS-2, WS-3 | Use its names and limits. The finding register answers its Client Runner requests. |
| Issues 1632–1635, 1670–1671, 1701, 1702 point 1 and 1718. Phase 4. | WS-1, WS-2, WS-3 | Record protocol, transport, fixture size, process, credential, history, receive and checkout boundaries. Follow tests-first build gates. |
| Decisions 1–29. | WS-1, WS-2, WS-3 | Scope, rollout, recipes, filesystem evidence, ordering and fixtures are assigned in the work items. |

| Sprint 5 check | Workstream and local evidence | Complete proof owner |
|---|---|---|
| A1 | WS-1 and WS-2. `TestSprint5SessionSetup`, `TestSprint5FastStart` and `TestSprint5OpenedDirectoryLaunch` prove exact input and directory. | Stack Checks. Create the project, see two applied growth steps and observe idle. |
| A2 | WS-2. `TestSprint5FastStart` proves immediate output before terminal. | Stack Checks. Assert idle and whole answer after application. |
| A3 | WS-2 and WS-3. `TestSprint5FastStart` and `TestSprint5DispatchReceipts` prove reuse, active refusal and command replay. | Stack Checks. Exercise server request keys and two stored user items. |
| A4 | WS-2. `TestSprint5TurnCancellation` covers exact cancellation, stale cancellation, withheld prompt and session continuation. | Stack Checks. Observe the applied note and succeeding reply. |
| A5 | WS-2. `TestSprint5TurnCancellation` and `TestSprint5GuardNative` cover the deadline and child. `TestSprint5StopBeforeSpawn` pins the report barrier. | Stack Checks. Observe the failed lead and delayed folder release. |
| A6 | WS-2. `TestSprint5StopBeforeSpawn` and `TestSprint5GuardNative` cover start and process cleanup, and `TestSprint5InventoryReplayOutput` exercises disconnect. | Stack Checks. Ask stop while offline, reconnect and verify its stored intent and resulting stopped lead. |
| A7 | WS-3. `TestSprint5DispatchReceipts` covers expired command refusal and a fresh exact stop. | Stack Checks. Verify that the server re-enqueues after the first expiry. |
| A8 | WS-2 and WS-3. `TestSprint5OutputLimits` and `TestSprint5InventoryReplayOutput` compare accepted text, offset and replay numbering. | Stack Checks. Restart the real server after applying a piece with its acknowledgement held. Compare the replacement watch. |
| A9 | WS-2 and WS-3. `TestSprint5GuardNative` and `TestSprint5NativeRecoveryBeforeDial` cover hard death in all three phases, child exit before Hello and exact cleanup evidence. | Stack Checks. Observe failed lead and released folder in PostgreSQL-backed records. |
| A10 | WS-3. `TestSprint5NativeRecoveryBeforeDial` and `TestSprint5DispatchReceipts` distinguish an unseen start from an inherited started receipt. | Stack Checks. Verify the server never frees the reservation while queued and the lead starts once. |
| A11 | WS-3. `TestSprint5DispatchReceipts` covers expired start and fresh cleanup. | Stack Checks. Advance server time to the eight-minute failure, prove the hold and observe release on return. |
| A12 | WS-1, WS-2 and WS-3. `TestSprint5InventoryPhases` and `TestSprint5InventoryReplayOutput` retain late start and output evidence and require verified stop before release. | Stack Checks. Confirm no revival and no early checkout reuse after the server timeout. |
| A13 | WS-2. `TestSprint5SessionSetup` and `TestSprint5PermissionRefusal` cover modes and both refusal responses. | Stack Checks. Verify the website default and persisted note. |
| A14 | WS-2. `TestSprint5AdapterPin` proves matching and mismatched checksum controls, and the native preflight verifies the selected service-user launch. | Stack Checks and orchestrator. Retain both installed-platform observations and the corrupt-artifact control. |
| A15 | WS-1 and WS-2. `TestSprint5OutgoingSecrets`, `TestSprint5CredentialRefresh` and `TestSprint5ReservedCheckout` cover the filter, unsafe keys and local evidence. | Stack Checks. Observe exact numbered output, stored thread and both programs' logs, and refuse the unsafe checkout. |
| A16 | WS-2 and WS-3. `TestSprint5FullBuffer` and `TestSprint5InventoryReplayOutput` prove no lost accepted bytes and independent stop. | Stack Checks. Stop as the live link drops, then compare applied text and stop note. |
| A17 | WS-1 and WS-2. `TestSprint5MakeRepository`, `TestSprint5MakeRepositoryAmbiguity` and `TestSprint5UnbornRelease` cover physical Git result and second lead evidence. | Stack Checks. Die after publish before report, see unknown, then let Add repository attach the folder without duplication. |
| A18 | WS-2. `TestSprint5Description` covers fitting prefix, fixed refusal and default mode. | Stack Checks. Observe the watch's usable cut list and unusable refusal. |
| A19 | WS-1 and WS-3. `TestSprint5CheckoutClaim` and `TestSprint5InventoryPhases` cover preparing and cleanup slots. | Stack Checks. Fill reported machine capacity and accept another project only after confirmed release. |
| A20 | WS-2 and WS-3. `TestSprint5FastStart` orders terminal reports after preceding output. | Website and Stack Checks. Hold the thread watch at its barrier. |
| A21 | WS-2 and WS-3. `TestSprint5RemovedStopsRunner` covers offline removal at the next verified connection. | Stack Checks. Observe retained project, failed lead and real group exit. |
| A22 | WS-1, WS-2 and WS-3 provide the machine behavior and installed recipe. | Owner with Stack Checks on the deployed stack. |

| History check | Workstream and local evidence | Complete proof owner |
|---|---|---|
| H1 | WS-3. Keep `TestHistoryWelcomeAdoptsAndReports` and add `TestSprint5HelloNumberingFence` and `TestSprint5FreshInventory` after higher-mark adoption or lost Welcome. | Stack Checks. Observe online and fresh facts applied by the real server. |
| H2 | WS-3. Keep startup with intact enrollment and a missing current store. Retain `TestRevisionTwoExecutableStop/missing_history_resumes`, and use `TestSprint5NativeRecoveryBeforeDial` for pre-dial runner composition. | Stack Checks. Recover through real admission. |
| H3 | WS-3. Keep the current receipt contract and `TestCommandLatestAttemptAndReplay`. | Server Link and Stack Checks. Audit the ledger and prove only the untouched command is offered. |
| H4 | WS-3. Keep `TestCommandRestartAndRecoveredReceipt`. | Server Link and Stack Checks. Verify no later restart delivery and no second exit. |
| H5 | WS-3. `TestHistoryWelcomePreservesReceipts` and `TestSprint5DispatchReceipts` keep exact original watermarks. | Stack Checks. Observe the old result settled and the look failure returned. |
| H6 | WS-3. `TestSprint5FreshInventory` and `TestSprint5InventoryReplayOutput` order retained events before fresh. | Stack Checks. Reset the real server within the retained range and apply exact replay. |
| H7 | WS-3. Retain `TestHistoryWelcomeRetries`. | Server Link and Stack Checks. Raise the real server's mark and observe online. |
| H8 | WS-3. `TestHistoryWelcomeRestartsAtCommit` and `TestSprint5InventoryReplacement` keep the no-frame-before-adoption boundary. | Stack Checks. Lose the reset Welcome, inspect the ledger and bell once, then deliver the waiting command. |
| H9 | WS-3. Keep `TestHistoryHelloUsesCommittedBounds` and `TestHistoryHelloSamplesAcrossAppend`. | Server Link and Stack Checks. Reject each impossible Hello at admission. |
| H10 | WS-3. Keep `TestHistoryWelcomeCoveredDamage`, the active late-scan recovery subtest and the original executable damage status and log. | Client native host tests and Stack Checks. Compare the preserved file, diagnostic, exit and no post-Welcome frame. |
| H11 | WS-3 has no browser surface. | Website and Stack Checks. Observe no old status or reason. |
| H12 | WS-3 keeps ordinary scan delivery and receipts. | Website, Server Link and Stack Checks. Observe retry, supersession and expiry. |
| H13 | WS-3. Keep the bounds fixtures and exercise valid Hello with higher and in-range Welcome in `TestSprint5FreshInventory`. | Server Link and Stack Checks. Restore under a staged result or prior run boundary and admit repeatedly. |

</details>

<details><summary><b>Guardrails triggered (gate 9)</b></summary>

| Repository rule | How this plan satisfies it |
|---|---|
| `AGENTS.md` keeps new code in the Go client and makes the three parts meet through the Protocol Buffers contract. | Runtime code edits only the task's six paths. It uses the generated names from the reviewed contract and adds no wire or web surface. |
| `AGENTS.md` credits copied code and keeps the old engine for reference. | The implementation uses the repository's helpers and upstream documentation. It copies no source. |
| `AGENTS.md` records decisions with dates and keeps private details out of documents. | This document, the decision log and the result use repository-relative source paths and no account, network or home-folder details. Follow-up issues go to the orchestrator. |
| `AGENTS.md` lands finished work through a pull request. | The orchestrator owns staging, commits, integration and the pull request. This fold writes the plan, decision log, scouting, round register and result. |
| Foundation rules 2, 6, 9 and 10 govern contract order, stored commands, safe output and tests. | Generated revision 3 precedes runtime work. The client uses the receipt owner and one filter. Paired tests run the two programs with real PostgreSQL. |
| The epic gives each file one writer, and Phase 4 requires tests first. | Write frozen tests from the design and demonstrate red assertions with typed stubs. Review named mutations one at a time on disposable branches, record the red evidence, then rerun the original setup on the exact proposed merge commit. |
| The task bounds worker execution. | Local fixtures avoid credentials, external connections and installed service managers. Run actual state-folder, platform service and database proofs on the assigned hosts. |

</details>

<details><summary><b>Execution sizing (gate 10)</b></summary>

| Unit | Work area | Scope | Complexity | Why this complexity | Attack pass | Depends on |
|---|---|---|---|---|---|---|
| 1. Reserved checkout and claims | backend | `client/backend` | medium | It adapts the existing descriptor and Git readers to one held checkout and two precise keys. | Yes | Generated contract. Parallel with 3 and 6. |
| 2. Unborn repository | backend | `client/backend` | medium | A bounded creation path adds one no-replace operation per platform. | Yes | 1. Parallel with 3–7 where their files are disjoint. |
| 3. Pinned adapter and scripted agent | backend | `client/backend` | medium | It validates one selected release recipe and supplies the disposable protocol fixture. | Yes | Native preflight, then parallel with 1 and 6. |
| 4. Guard and recovery journal | backend | `client/backend` | medium | It implements the specified child, pipe and journal with a small native identity boundary. The turn state is in item 7. | Yes | 1. Parallel with 2, 3 and 6. |
| 5. Description and session setup | backend | `client/backend` | medium | It uses the pinned protocol subset for session setup and deterministic choice collection. | Yes | 3 and 4. Parallel with 2 after item 6 provides its decoder interface. |
| 6. Screened ordered output | backend | `client/backend` | medium | It extends the existing filter and keeps one per-agent output budget. The session lifecycle is in item 7. | Yes | Generated contract. Parallel with 1–5 before composition. |
| 7. Runner lifecycle and turn controls | backend | `client/backend` | medium | It composes the verified guard, folder, session and output interfaces around the single active turn. | Yes | 1, 4, 5 and 6. Parallel with 2. |
| 8. Stored action dispatch and event validation | backend | `client/backend` | medium | It reuses receipt and replay handling for the new arms and adds one short numbering fence. | Yes | 2, 5, 6 and 7. |
| 9. Process composition and held-start inventory | backend | `client/backend` | medium | It composes completed units with one snapshot and adapts the client-side active fixtures. The orchestrator owns the integrated flip. | Yes | 7 and 8. The integrated native tests also need the paired revision cutover. |

Load. One vendor supplied the planner, four plan reviewers and the fold planner. The same vendor supplies nine test writers, nine builders and nine post-build review seats. There are 33 assignments, with 27 build assignments remaining. Distinct seats handle frozen tests, implementation and code review. The cross-vendor rule is unmet by the owner's decision of 2026-11-26. The orchestrator checks the 27 remaining assignments against vendor allowance at dispatch. Scope passed as `ok: client/backend`. The orchestrator links the epic row.

</details>

<details><summary><b>Attack log (gate 7, tier M)</b></summary>

| Round | New findings | Outcome |
|---|---|---|
| 1 | 41 findings. | The [round register](attack/round-1-findings.md) records every disposition. Status stays `attack` for the orchestrator. |

</details>
