# Stage 2, part 11. The testing client

This document is a design.
It is part 11 of the work after the move, in `.plans/epics/go-rewrite/epic.md`, "The work after the move".
It was written on 2026-12-02 against the code at commit `9382fde9`, and it was not reviewed.
Every field number below is written as "next free", with today's next free number in brackets, because the orchestrator merges the contract changes of parts that are designed at the same time.
[Order of work](../../.plans/epics/go-rewrite/epic.md#the-work-after-the-move) · [The feature, "A test runner that the product owns"](../features.md#a-test-runner-that-the-product-owns) · [Website checklist, "Status, Actions, and workflows"](../website-checklist.md#status-actions-and-workflows)

## What "the testing client" means here

The epic names this part "The testing client" and gives no further words.
The features list has one entry with that name: the second kind of client in "A test runner that the product owns", which the owner raised on 2026-11-29 and made precise the same day.
This design reads the part as that entry.
It does not read the part as the scripted harness of the paired checks (`src/linktest/testdata/stand-in/`), which is a test fixture and needs no design of its own.
This reading is choice 1 for the owner.

## Words used in this design

- **The testing client** is the client program of a machine that has the role "Tests". It runs tests for the server and reports their results.
- **A runner** is one machine with the role "Tests".
- **A test definition** is the file `.lgtm/tests.json` of a repository, in JavaScript Object Notation (JSON). It names the suites, the commands, and what each suite needs.
- **A suite** is one entry of a test definition, such as the Go tests or the browser tests.
- **A leg** is one suite on one operating system. A suite that names Linux and macOS has two legs.
- **An item** is the smallest piece that a runner runs in one process: one Go test function, or one file of a browser suite.
- **A source** is a compressed archive of one Git tree. Its name is the tree's identifier.
- **A part** is the set of items of one leg that one runner runs in one run.
- **Test time** is the sum of the durations of the items of a suite. **Wall time** is the time from the start of a run to its end.

## Decisions

| Date | Decision |
|---|---|
| 2026-11-23 | The product is three parts: the website, the server and the client. They meet only through the contract in Protocol Buffers. |
| 2026-11-28 | Nothing has shipped. A contract changes in place, and no design keeps compatibility with an earlier server or client. |
| 2026-11-29 | LGTM Studio owns how tests run, and an agent only writes them. A testing client is a second kind of client. The server spreads one run over every joined runner. Each runner reports its operating system, processor type, processors, memory and tools. A test names what it needs, and the server assigns it to a runner that fits. When no runner fits, the run says so by name. |
| 2026-11-29 | On one machine, the testing client runs tests side by side, as many at a time as the machine has processors. Each run gets a database in memory that never flushes to disk. It measures every test and reports the slowest ones. It holds a budget for a suite and for a test. It runs only the affected tests when it can tell, and the whole suite on request. The owner sets the budget, and an agent may not. |
| 2026-11-29 | Test wall time is a requirement. A new Go test takes no more than about 20 seconds. The disposable PostgreSQL of the tests runs on a memory file system. |
| 2026-11-30 | Testing is in proportion: a few end-to-end checks for each visible outcome, and unit tests for new code. |
| 2026-11-30 | Agents run in bubblewrap on Linux and Seatbelt on macOS. That is part 12, after this part. |
| 2026-12-01 | The owner ordered the parts of stage 2, and this is part 11. The owner kept the checklist lines of the Actions view for part 9, the rest of the website. |
| 2026-12-01 | A designer's additions are not approved by being in a design. The additions of this design are listed apart, and no work item builds them. |
| 2026-11-30 | Builders change visible texts as their item needs, and list every change afterwards for the owner to read. |
| 2026-12-02 | What the website mock in `src/frontend/` shows is decided. The earlier choices of this design are taken below. |
| 2026-12-02 | The owner decided that the checks of agents come before full runs in each runner's queue (rule 40), that a new proposal and a failed run that the owner started reach the bell (rules 62 and 63), and that each run has a cap of memory (rules 64 to 66). |
| 2026-12-02 | The owner kept for later a source sent as the difference from a tree that the server holds, which is useful but easy to get wrong. |
| 2026-12-02 | The owner accepted, after an explanation, a suite budget proposed from the suite's first full run (rules 32a to 32c). The owner kept for later a speed factor for each machine, and decided that a failed part's folder is not kept for inspection. |
| 2026-12-02 | The owner decided that two additions are built later: tests that fail at random, found from their history, and a comment beside a test that names what it needs, in the manner of `runs-on` of GitHub Actions. |

## What happens today

These facts were read in the code at `9382fde9`.

- **An agent runs tests with its own commands, on its own machine.** The shipped role files tell a builder and a test writer to run the tests. Nothing in the server measures how long they take.
- **The stage 1 build loop leaves the test runs to the lead's shell.** The design of part 3 lists "the test runner's narrow runs" and "the full suite of 5 Verify" among the steps that the server does not enforce in stage 1. The workflow settings already hold a switch `tests` (`WorkflowSettings.tests` in `lgtm/v1/work.proto`).
- **Three scripts are the first steps.** `scripts/go-test-pool.sh` runs every Go test in its own process, as many at a time as asked, and prints the ten slowest tests. `deploy/test/with-postgres.sh` starts a disposable PostgreSQL in Docker on a memory mount with `fsync=off`, and passes its address in `LGTM_TEST_POSTGRES`. `scripts/remote.sh` copies a working tree with its uncommitted files to another computer over Secure Shell (SSH) and runs the tests there, in a limited number of slots.
- **Every approved machine is a machine for agents.** The client scans for harnesses at its start (`src/client/internal/link/report.go`). The facts of a machine are its operating system, cores, memory, client version, workspace, agent limit and repository root (`Facts` in `lgtm/link/v1/events.proto`). The client already reads the processor type (`sysinfo.Facts.Arch`), and the link does not carry it.
- **The link carries small messages.** A link message is at most 64 kibibytes (KiB), and an event at most 48 KiB (`src/client/internal/link/replay.go`). `GetStartInstructions` and `CallTool` are calls beside the stream, authorized by the header `Lgtm-Link-Token` (`src/server/internal/link/unary.go`).
- **The server holds no files.** Its image has no Git, its root is read-only, and it has no data volume (`deploy/server.Dockerfile`, `deploy/compose.yaml`). Its state is in PostgreSQL and OpenBao.
- **The client relays an agent's tool call.** The tool server of a start relays each call over the runner's socket, and the client sends it with `CallTool` (`src/client/internal/runner/tools_socket.go`). `finish_task` takes an optional commit.
- **LGTM Studio can write to an agent.** `agents.Service.SendNotice` stores a message to an agent and delivers it when the agent can receive it (`src/server/internal/agents/sweep.go`).
- **The website's Actions tab shows sample data only** (`src/frontend/src/actions-data.ts`). Its checklist lines wait for part 9.

## What the owner observes when this part is done

### Sprint 1: a test run on a testing machine

- **A machine can be joined for tests only.** The approval dialog has two switches, "Agents" and "Tests". A machine with only "Tests" shows no harnesses, is never offered for a repository, and receives no sign-in of a harness.
- **A testing machine says what it is.** Its row on the Machines page shows its operating system, processor type, processors, memory, test slots, and the tools it found with their versions.
- **A builder's check runs on the testing machine.** A builder calls `run_tests` with uncommitted changes. Within seconds, the project's Actions tab shows the run with the commit, the words "with changes", its suites, the machine of each suite, and a count of tests done. The builder's machine runs no test process.
- **Waiting is shown apart from work.** While the run is open and the builder has nothing else to do, the builder shows "Waiting for tests" instead of "Idle".
- **The result reaches the agent and the page.** When the run ends, the builder receives a message with the outcome, the failed tests, the tests over budget, and the ten slowest tests with their times. The run's page shows the same, with the output of each failed test.
- **Each run has a database in memory.** A suite that asks for PostgreSQL gets a disposable server on a memory file system, without flushes to disk. It is gone when the part ends.
- **The owner holds the budgets.** The repository's Tests view shows the approved test definition and the budget of each suite and of a test, with exceptions for named tests. A test over its budget makes the run "Over budget" and is named. No tool of an agent changes a budget.
- **An agent's change to the test definition waits for the owner.** When a run sees a `.lgtm/tests.json` that differs from the approved one, the run uses the approved one, and the Tests view shows the new file as a proposal. The owner approves it or rejects it.
- **A test that no runner fits is named.** A suite for macOS with no runner on macOS ends as "No machine fits" with the words "macOS". The other suites run. Nothing is skipped silently.

### Sprint 2: the pool

- **One run spreads over several machines.** A run of a large suite shows one part on each fitting testing machine. From the second run on, the parts are close in length, because the server plans them with the measured times of earlier runs.
- **A macOS leg goes to a macOS runner by itself.** No agent chooses the machine.
- **A runner that goes away does not lose the run.** When a runner goes offline, its unfinished tests move to another runner, and the run ends normally.
- **A check runs only the affected tests.** `run_tests` with the scope "changed" runs the Go packages that a change can affect, and skips a suite whose files did not change. The scope "all" runs everything.
- **A build task needs a verified run.** While the workflow's switch `tests` is on, `finish_task` requires a run of the commit's tree. The run must pass or have only [verified existing failures](2026-12-11-scoped-tests-and-held-gates-design.md#when-existing-failures-count-toward-completion). A run of uncommitted changes counts for the commit that holds exactly those changes.
- **The time is recorded beside the verdict.** A finished build task shows its test time and wall time beside the reviewer's verdict. The Tests view shows the trend of the last 30 full runs of each suite.
- **The owner runs the whole suite.** "Run all tests" on the repository's Tests view runs every suite on the head of the base branch.
- **A first full run proposes a budget.** After the first full run of a suite without a budget, the Tests view shows a proposed budget of the suite beside "Accept". The budget applies only after "Accept".
- **A test that fails only beside others is named.** A failed test runs once more alone. If it passes alone, it is reported as "Fails beside other tests".

### Sprint 3: premade settings for common stacks

- **A new repository starts without a file.** A repository with `go.mod` and no test definition runs its Go tests with the shipped Go settings. A repository with Playwright runs its browser tests by file, and a Python repository runs `pytest` by file.

## The rules

### A role of the existing client

1. The testing client is the existing program `lgtm-client` with the role "Tests". A machine joins with the same token and is approved on the same page.
2. As of 2026-12-24, the machine roles are Agents, Tests and Preview. The approval dialog selects all three roles by default. The owner can change the roles on Machines or Tests. At least one role stays on. The same checks apply in all four deployment modes.
3. The server refuses to turn "Agents" off while the machine holds a repository or a running agent, with `failed_precondition`.
4. The roles reach the machine in its standing (`MachineState`), under the existing rules of revisions. A change of roles raises the revision.
5. A machine without the role "Agents" does not scan for harnesses. It answers every agent and folder command, and `DescribeHarness`, with `COMMAND_OUTCOME_UNSUPPORTED`. `ScanHarnesses` scans only its test tools there. The server sends it no agent or folder command, offers it for no repository, and gives it no sign-in of part 6.
6. A machine without the role "Tests" answers every test command with `COMMAND_OUTCOME_UNSUPPORTED`. The server sends it none.
7. A machine with the role "Tests" reports its processor type in `Facts`, and its tools in `TestToolsFound` after each scan. The scan reads the versions of `go`, `node`, `pnpm`, `npm`, `python3`, `uv`, `docker`, `git`, PostgreSQL (`initdb` and `pg_ctl`), and on macOS `xcodebuild`, each with a bounded `--version` that stops after 2 seconds.
8. The test slots of a runner are how many items it runs at a time. The default is the number of processors. The owner sets a number from 1 to the number of processors.

### What a runner may reach

9. A runner receives only the approved test definition and the sources of the parts that the server gives it. It receives no sign-in of a harness, no link of a repository, and no token of a connection.
10. A runner keeps the caches of each repository apart, under `tests/caches/<repository id>/` in the client's state folder: the Go build and module caches, the package store of Node, the browsers of Playwright, and the caches of `uv` and `pip`.
11. A test process gets a home folder and a temporary folder of its own part, the client's search path, the caches of its repository, the variables of its suite, and the variable of its database. It gets no variable that starts with `LGTM_`, `CLAUDE_`, `CODEX_`, `ANTHROPIC_` or `OPENAI_`, except the database variable that the suite names.
12. A suite with `"network": "loopback"` runs each process in a new user and network namespace that holds only loopback, on Linux. On macOS the setting changes nothing. This is the browser suite's existing need, because Chromium drops its connections when containers add or remove network interfaces.
13. The output of a test passes the client's outgoing filter, as the output of an agent does.
14. A test process runs without a sandbox until part 12. Part 12 decides whether the isolation of agents applies to test processes (choice 12).

### How the code under test reaches a runner

15. The machine of the agent makes the source. When the tool server relays `run_tests`, the client snapshots the agent's working folder before it sends the call. The agent's turn waits for the call, so no edit lands between the call and the snapshot.
16. Without a named commit, the snapshot is the tree of every file that Git would see: the tracked files and the new files that are not ignored. The client builds it with a temporary index file: `git read-tree HEAD`, `git add -A`, and `git write-tree`. The agent's own index and its `HEAD` do not change. The source names `HEAD` as its commit, and says "with changes" when the tree differs from the tree of `HEAD`.
17. With a named commit, the source is that commit's tree, and it has no changes. A commit that the folder does not hold is a tool error.
18. The source is `git archive --format=tar.gz` of the tree. It is at most 256 mebibytes (MiB). A larger one is a tool error, and no run is made. The files of a submodule are not in the source.
19. The client asks the server with `HasTestSource` whether it holds the tree. If not, it sends the source with `PutTestSource`: one header, then parts of at most 32 KiB in order. The server stores the source when the byte count and the Secure Hash Algorithm 256 (SHA-256) digest of the header match, and refuses it otherwise.
20. The server keeps a source in PostgreSQL, in chunks of 1 MiB. The hourly sweep removes a source that no open run uses and that no run used for 48 hours. Above 8 gibibytes (GiB) of sources, it removes the oldest unused sources first. The nightly backup of sprint 10 leaves the chunks out.
21. A runner fetches a source with `GetTestSource` and checks its SHA-256. It keeps up to 2 GiB of sources by tree, and removes the least recently used one first. It unpacks the source into a folder of the part and removes that folder when the part ends.
22. For a run that the owner starts, the server sends `PackTestSource` to the machine of the repository's main checkout. That client snapshots the head of the base branch as in rule 17, sends it as in rule 19, and reports `TestSourcePacked`.
23. With the source, the client sends the content of `.lgtm/tests.json` in the tree (at most 16 KiB), the marker words of rule 35, and from sprint 2 the changed paths of rule 54.

### The test definition

24. A repository describes its tests in `.lgtm/tests.json`. The file is a JSON object of at most 16 KiB with one key, `suites`, a list of 1 to 16 suites. A key that this rule does not name makes the file invalid.
25. A suite has these keys.
    - `key`: a word of 1 to 32 lowercase letters, digits and dashes, starting with a letter, unique in the file.
    - `kind`: `go` or `command`. Sprint 3 adds `playwright` and `pytest`.
    - `os`: a list of `linux` and `macos`. The default is `["linux"]`. Each entry is a leg.
    - `needs`: an object with `arch` (a list of `amd64` and `arm64`), `tools` (a list of names, each with an optional `>=` and a dotted version), `memory_gigabytes`, and `processors`. Every key is optional.
    - `services`: an object whose only key is `postgres`, which holds `variable`, the name of the variable that receives the database's address.
    - `prepare`: up to 8 shell commands of at most 1 KiB each, run in order in the source folder before the list.
    - `paths`: up to 64 patterns of the paths that the suite cares about, in the syntax of Git's path patterns.
    - `env`: up to 32 variables, under the rule of the client's `agent_environment` for names.
    - `network`: `any` or `loopback`. The default is `any`.
    - One object named after the kind. `go` has `packages` (a list, default `["./..."]`), `race`, `tags` and `flags`. `command` has `whole`, a command that runs the suite as one item, or `list` and `run`, where `list` prints one item on each line and `run` holds `{item}`, which the runner replaces with the shell-quoted item.
26. A run uses the definition that the owner approved for the repository, never the file in the source as it is.
27. When the file in the source differs from the approved one, the server stores it as a proposal of the repository, once for each SHA-256. A file that is not valid becomes a proposal with its error, which the owner can only reject.
28. The owner approves or rejects a proposal on the Tests view. An approval replaces the approved definition for the next run. An open run keeps the definition it started with. The run records the SHA-256 of the definition it used.
29. From sprint 3, a repository without an approved definition takes the shipped settings of rule 35 when the markers of the source match one of them. Otherwise `run_tests` is refused with `NO_TEST_DEFINITION`, and the file of the source, when present, becomes a proposal.

### Budgets

30. Budgets live on the server, for each repository and suite. A key `budget` in the file makes the file invalid. Only an owner session sets them, through `SetTestBudgets`. No tool of an agent reads them for change.
31. The budget of a test defaults to 20 seconds, the owner's rule of 2026-11-29. The owner can name a test with a budget of its own.
32. The budget of a suite is a test time: the sum of the durations of the suite's items in one run. It has no default until the owner sets one (choice 6).
32a. When a full run of rule 12 ends and a suite of it has no budget and no proposal, the server proposes a budget for that suite, by the owner's decision of 2026-12-02. The proposal is the suite's test time in that run times 1.5, rounded up to whole 10 seconds, and within the bounds of `SetTestBudgets`. A suite that errored or failed in that run gets no proposal from it.
32b. The Tests view shows the proposal beside the suite's budget, with the run it came from and "Accept". "Accept" saves it through `SetTestBudgets`, and the owner may change the number before saving.
32c. A proposal never applies by itself. It stays until the owner sets a budget of that suite, which removes it. No later run replaces it.
33. A test over its budget keeps its own outcome and is listed as over budget. A suite with such a test, or over its own budget, ends "Over budget" when nothing failed. The run names the tests over budget and, for a suite over its budget, its ten largest items.
34. A runner stops a test at three times its budget, and at no less than 60 seconds. The outcome is "Stopped at the limit", which is a failure. The paired checks shorten the minimum through a client option.

### Premade settings

35. The server ships three sets of suites in sprint 3, chosen by marker words that the client reports from the root of the source.
    - **Go**, for the marker `go.mod`: a suite `go` of the kind `go` with `packages: ["./..."]`, `paths` for Go files, `go.mod`, `go.sum` and `testdata`, and `prepare: ["go mod download"]`. The marker `go-darwin` (a file whose name ends in `_darwin.go` or `_darwin_test.go`) adds the leg `macos`.
    - **Node with Playwright**, for the markers `package.json` and `playwright`: a suite `browser` of the kind `playwright` with `network: "loopback"`, and `prepare` with the install command of the lock file that is present (`pnpm-lock.yaml` or `package-lock.json`) and `playwright install chromium`.
    - **Python**, for the marker `pyproject.toml` or `requirements.txt`: a suite `python` of the kind `pytest`, with `uv sync` when `uv.lock` is present, and `pip install -r requirements.txt` otherwise.
36. A repository whose markers match several sets gets the suites of each. The Tests view shows which set a suite came from. The owner can replace them with a file, through a proposal.

### Choosing runners

37. A leg fits a runner when the runner has the role "Tests", is approved, runs the leg's operating system, and meets every entry of `needs`. A tool with a version needs a reported version that is equal or higher, compared number by number.
38. When no approved runner fits a leg, the leg ends at once as "No machine fits", with each unmet need: the operating system, the processor type, a tool, the memory, or the processors. The run continues with its other legs.
39. When fitting runners exist and none is online, the leg waits. After 15 minutes it ends as "No machine fits", with the need "online".
40. A runner does one job at a time: a list or a part. The server queues the jobs of each runner in two classes. The jobs of checks, the runs that an agent made with `run_tests`, come first. The jobs of full runs, the runs that the owner made with "Run all tests", come after them. Within a class, jobs keep the order of the runs' creation. A job that has started is never stopped for a check. This follows the owner's decision of 2026-12-02.

### A run

41. A run is made by `run_tests` of an agent, or by "Run all tests" of the owner. `run_tests` takes the scope `changed` or `all`, an optional list of suites, and an optional commit. It answers with the run's identifier at once, and the agent can end its turn.
42. For each leg, the server sends `ListTests` to the fitting runner that can start first. The runner fetches the source, runs `prepare`, and lists the items. The kind `go` compiles each package's test program with `go test -c` and lists `-test.list '^(Test|Example)'`. An item of the kind `go` is the import path and the test's name, separated by one space. A package that does not compile is one item, its import path followed by `[build failed]`, which fails with the compiler's output.
43. The runner reports the selected items, sorted, in `TestsListed` pages of at most 40 KiB. A leg with no selected item ends as "Not affected", which counts as passed.
44. In sprint 1, the lister runs every item of its leg. From sprint 2, the server plans the parts by rule 51.
45. The runner runs the items of a part as many at a time as its slots, each in its own process, the longest expected first. It measures each item from the start of its process to its end. It sends results in `TestResults` events of at most 40 KiB, with the last 16 KiB of the output of each failed item.
46. A suite with `services.postgres` gets one disposable PostgreSQL 16 for its part. With Docker, the runner starts the image of `deploy/test/with-postgres.sh` with a memory mount as its data folder. Without Docker and with the PostgreSQL programs, it uses a folder in `/dev/shm` on Linux, and on macOS a memory disk made with `hdiutil`. Either way it runs with `fsync=off`, `synchronous_commit=off` and `full_page_writes=off`, listens on loopback only, and has one login that may create databases. The runner removes it when the part ends.
47. A part ends with `TestPartEnded`: finished, preparation failed, source unavailable, a tool missing, stopped, or interrupted. A client that restarts during a part reports it as interrupted.
48. A suite's outcome is the worst of its items: errored, failed, over budget, then passed. A run's outcome is the worst of its legs in the order errored, failed, no machine fits, over budget, stopped, passed.
49. When a run ends, the agent that asked receives one message through `SendNotice`: the outcome, the test time and wall time, up to 20 failed tests with 2 KiB of output each, the tests over budget, and the ten slowest tests. It reads the rest with `read_test_run`.
50. An idle agent with an open run of its own is "Waiting for tests" on the website. The website derives this from the run's agent and the agent's state.

### The pool (sprint 2)

51. The server plans the parts of a leg after its list. The expected time of an item is the median of its last five durations in this repository, suite and operating system. An item without history takes the median of the suite's known items, or one second. The server gives the items, longest first, each to the fitting runner with the earliest expected end. A runner's expected end is its queued work, plus its measured preparation time of this suite (60 seconds without history), plus its items' expected times divided by its slots. A runner that would end no earlier than without it gets no part.
52. A part carries the names of its items in `RunTestPart` pages of at most 40 KiB. The lister keeps its prepared folder for its own part. A runner runs only the named items. A named item that the runner cannot find fails as "Missing".
53. When a runner is offline for 60 seconds, the server sends its items without a result to another fitting runner as a new part, and asks the old runner to stop that part. Late results of a moved part are acknowledged and ignored.
54. The scope `changed` uses the paths that changed between the source and a base commit. The base is the start commit of the agent's own worktree, or of its lead's worktree for a worker in its lead's folder. When the client has no base, or more than 500 paths or 24 KiB of paths changed, the changed paths are unknown, and every suite runs in full.
55. A leg is affected when a changed path matches its `paths`. For the kind `go`, a changed path belongs to the package whose folder is its nearest ancestor, and a folder `testdata` belongs to the package above it. The lister runs the packages whose dependencies in the module include a changed package. A changed path that matches `paths` and belongs to no package runs the whole leg. For the other kinds, an affected leg runs in full.
56. After its pool, a runner runs each failed item once more alone, at most 10 in a part. An item that passes alone ends as "Fails beside other tests", which is a failure that the review names.
57. While the workflow's switch `tests` is on, `finish_task` with "complete" on a build task needs a commit and a run of the same repository whose tree is the commit's tree. The run must pass or meet the rule for verified existing failures. The client adds the tree of the named commit to the call. Otherwise the call is refused with `TESTS_NOT_PASSED` and a sentence that names the newest run of that tree, or says that none exists. A tests task and a review task are not held by this rule.
58. The task records the run that passed. The review brief of the task names the run, its test time and its wall time.
59. The shipped reviewer role lists two findings: a test that waits on a real time limit of the product, and a test that cannot run beside other tests. The builder and test writer roles name `run_tests` as the way to run tests.
60. "Run all tests" makes a run with the scope `all` on the head of the base branch of the repository's main checkout, whose machine must be online. Otherwise the call gets `failed_precondition`.
61. The server keeps a run's summary for one year, and its item results for 30 days. It keeps the last five durations of each item for as long as the item exists.

### The bell (sprint 1)

These rules follow the owner's decision of 2026-12-02.

62. An open proposal of a test definition is an entry of the bell, with the repository's name, until the owner approves or rejects it.
63. A run that the owner started and that ends errored, failed, over budget, or with no machine that fits, is an entry of the bell for 24 hours, with the repository's name and the outcome. A later run of the owner in the same repository that passes removes it. A run that an agent started never reaches the bell, because its agent hears of it.

### A cap of memory for each run (sprint 1)

These rules follow the owner's decision of 2026-12-02.

64. On Linux, a runner runs every process of a part inside a systemd user scope of the slice `lgtm-tests.slice`, as `scripts/remote.sh` does for its commands. The slice's `MemoryMax` is the runner's memory minus 2 gibibytes, or 80 percent of it when that is less, and its `MemorySwapMax` is 0. The disposable PostgreSQL of the part runs in the same slice.
65. The scope runs without the session bus address, so that a browser cannot move itself out of the slice, as `scripts/remote.sh` already found.
66. A process that the cap ends fails its item with its output and the words "Ended at the memory cap". A runner without a systemd user session, and a runner on macOS, runs without a cap, and its row on the Machines page shows "No memory cap".

## Contract changes

Link revision 4 and the public interface are amended in place.
Each named field, each arm of a oneof and each enum value after its zero value takes the next free number. The number in brackets is today's next free number.
Every identifier is a canonical version 7 universally unique identifier (UUID), unless a row says otherwise. A tree identifier is 40 or 64 lowercase hexadecimal characters.

### Link revision 4

| File and message | Exact fields |
|---|---|
| `lgtm/link/v1/tests.proto`, new: tools and sources | `TestTool` has `string name = 1` and `optional string version = 2`. `TestToolsFound` has `repeated TestTool tools = 1` and `bool memory_cap = 2`, whether rule 64 holds on that runner. `AgentStartRef` has `string agent_id = 1` and `string start_id = 2`. `TestSourceHeader` has `oneof owner { AgentStartRef agent = 1; string run_id = 2; }`, `string tree_id = 3`, `uint64 size_bytes = 4` and `bytes sha256 = 5`. `TestSourceChunk` has `oneof part { TestSourceHeader header = 1; bytes data = 2; }`. On 2026-12-02 the contract split it into `PutTestSourceRequest` and `GetTestSourceResponse`, each with this oneof, because the lint rules give each call a request and a response of its own. `HasTestSourceRequest` has `TestSourceHeader header = 1`. `HasTestSourceResponse` has `bool held = 1`. `PutTestSourceResponse` has `bool stored = 1`. `GetTestSourceRequest` has `string job_id = 1` and `string tree_id = 2`. |
| `lgtm/link/v1/tests.proto`: the source of a run | `TestSource` has `string tree_id = 1`, `optional string commit = 2`, `bool with_changes = 3`, `bool changed_paths_known = 4`, `repeated string changed_paths = 5`, `optional string definition = 6` and `repeated string markers = 7`. `TestScope` has `TEST_SCOPE_UNSPECIFIED = 0`, `TEST_SCOPE_CHANGED = 1` and `TEST_SCOPE_ALL = 2`. |
| `lgtm/link/v1/tests.proto`: commands | `ListTests` has `string run_id = 1`, `string job_id = 2`, `string suite_key = 3`, `string os = 4`, `string tree_id = 5`, `uint64 source_bytes = 6`, `bytes source_sha256 = 7`, `string definition = 8`, `TestScope scope = 9`, `bool changed_paths_known = 10` and `repeated string changed_paths = 11`. `RunTestPart` has `string run_id = 1`, `string job_id = 2`, `optional string list_job_id = 3`, `string suite_key = 4`, `string os = 5`, `string tree_id = 6`, `uint64 source_bytes = 7`, `bytes source_sha256 = 8`, `string definition = 9`, `uint32 page = 10`, `uint32 pages = 11`, `repeated string items = 12`, `uint32 test_budget_milliseconds = 13`, `repeated TestBudgetException exceptions = 14` and `bool solo_rerun = 15`. `TestBudgetException` has `string item = 1` and `uint32 budget_milliseconds = 2`. `StopTestJob` has `string job_id = 1`. `PackTestSource` has `string run_id = 1`, `string resolved_path = 2`, `optional string first_commit = 3` and `string branch = 4`. |
| `lgtm/link/v1/tests.proto`: reports | `TestsListed` has `string job_id = 1`, `uint32 page = 2`, `uint32 pages = 3`, `uint32 item_count = 4`, `repeated string items = 5`, `uint32 prepare_milliseconds = 6` and `optional TestJobFault fault = 7`. `TestResults` has `string job_id = 1` and `repeated TestItemResult results = 2`. `TestItemResult` has `string item = 1`, `TestItemOutcome outcome = 2`, `uint32 duration_milliseconds = 3` and `optional string output = 4`. `TestPartEnded` has `string job_id = 1`, `TestJobFault fault = 2`, `uint32 prepare_milliseconds = 3`, `uint64 wall_milliseconds = 4`, `uint32 result_count = 5` and `optional string output = 6`. `TestSourcePacked` has `string run_id = 1`, `oneof result { TestSource source = 2; TestJobFault fault = 3; }`, `uint64 size_bytes = 4` and `bytes sha256 = 5`. |
| `lgtm/link/v1/tests.proto`: enums | `TestItemOutcome` has `TEST_ITEM_OUTCOME_UNSPECIFIED = 0`, then `PASSED`, `FAILED`, `SKIPPED`, `STOPPED_AT_LIMIT`, `MISSING`, `FAILS_BESIDE_OTHERS` and `MEMORY_CAP`, each with the prefix `TEST_ITEM_OUTCOME_`. `TestJobFault` has `TEST_JOB_FAULT_UNSPECIFIED = 0` for a job that finished, then `PREPARE_FAILED`, `SOURCE_UNAVAILABLE`, `TOOL_MISSING`, `DEFINITION_INVALID`, `STOPPED`, `INTERRUPTED` and `OTHER`, each with the prefix `TEST_JOB_FAULT_`. |
| `lgtm/link/v1/link.proto`, `LinkService` | Add `rpc HasTestSource(HasTestSourceRequest) returns (HasTestSourceResponse)`, `rpc PutTestSource(stream PutTestSourceRequest) returns (PutTestSourceResponse)` and `rpc GetTestSource(GetTestSourceRequest) returns (stream GetTestSourceResponse)`, the names of 2026-12-02. All three are calls beside the stream under the rules of `GetStartInstructions`. |
| `lgtm/link/v1/commands.proto` | Add `ListTests list_tests` [55], `RunTestPart run_test_part` [56], `StopTestJob stop_test_job` [57] and `PackTestSource pack_test_source` [58] to `Command.action`. Add `bool runs_agents` [5], `bool runs_tests` [6] `uint32 test_slots` [7] and `bool runs_previews` [120] to `MachineState`. On 2026-12-02 the contract moved the arms from 45 to 48 and the fields from 4 to 6, after parts 6, 8 and 9. |
| `lgtm/link/v1/events.proto` | Add `optional string arch` [8] to `Facts`. Add `TestToolsFound test_tools_found` [55], `TestsListed tests_listed` [56], `TestResults test_results` [57], `TestPartEnded test_part_ended` [58] and `TestSourcePacked test_source_packed` [59] to `Event.report`. On 2026-12-02 the contract moved the arms from 46 to 50, after parts 6, 8, 9 and 10. |
| `lgtm/link/v1/tools.proto` | Add `RunTestsRequest run_tests` [46] and `ReadTestRunRequest read_test_run` [47] to `CallToolRequest.tool`, and `RunTestsResult run_tests` [46] and `ReadTestRunResult read_test_run` [47] to `CallToolResponse.result`, moved from 42 and 43 on 2026-12-02 after parts 9 and 10. `RunTestsRequest` has `TestScope scope = 1`, `repeated string suites = 2`, `optional string commit = 3` and `TestSource source = 4`. `RunTestsResult` has `string run_id = 1` and `repeated TestLegStatus legs = 2`. `TestLegStatus` has `string suite_key = 1`, `string os = 2` and `string state = 3`, a word of the public `TestLegState`. `ReadTestRunRequest` has `string run_id = 1`. `ReadTestRunResult` has `string text = 1`, the server's account of the run, at most 32 KiB. Add `optional string tree_id` [10] to `FinishTaskRequest`. Add `TOOL_REFUSAL_KIND_TESTS_NOT_PASSED` [47], `TOOL_REFUSAL_KIND_NO_TEST_DEFINITION` [48] and `TOOL_REFUSAL_KIND_UNKNOWN_TEST_RUN` [49] to `ToolRefusalKind`, moved from 46 to 48 on 2026-12-02 after part 9. The tool server lists `run_tests` and `read_test_run` in the sets of a lead, a worker and the agent of a repository. |

Bounds and checks:

- A suite key follows rule 25. An operating system is `linux` or `macos`. An item is valid text without a zero byte or a line break, at most 1 KiB. A tool name is at most 32 bytes of lowercase letters, digits and dashes, and a version at most 64 bytes.
- `test_slots` of 0 means the number of processors. A chunk's `data` is 1 to 32 KiB. A source is at most 256 MiB. `sha256` is 32 bytes.
- `PutTestSource` and `HasTestSource` with an `agent` owner come from the agent's machine, for its current start. With a `run_id` owner they come from the machine that received that run's `PackTestSource`.
- `GetTestSource` comes from a runner that holds an open job of a run whose source is that tree.
- An output is at most 16 KiB, cut at a character boundary from the start. A `TestsListed` or `RunTestPart` page holds at most 40 KiB of items, and a run holds at most 20,000 items in a leg.
- `RunTestsRequest.source` is filled by the client, never by the agent. The tool server refuses an argument `source` or `tree_id` from the agent as an undeclared argument. A `RunTestsRequest` whose tree the server does not hold for that agent gets `invalid_argument`.
- `ListTests` and `RunTestPart` are answered with `COMMAND_OUTCOME_DONE` when the runner has recorded the job, and the job's reports follow. A runner that holds another job answers `COMMAND_OUTCOME_FAILED`, and the server queues the job again.

### Public interface

Add `TestService` in `lgtm/v1/tests.proto`. Every call requires a website session. Each mutation requires `Lgtm-Request-Key` under the rules of `AgentService`. `GetServer` lists `lgtm.v1.TestService` when the server has it.

| Call or message | Exact fields |
|---|---|
| `WatchTestRuns(WatchTestRunsRequest) returns (stream WatchTestRunsResponse)` | The request has `string repository_id = 1` and `optional string project_id = 2`. The response has `repeated TestRun runs = 1` and `FeedPosition position = 2`, the newest 50 runs, as a whole snapshot on open and after each committed change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { TestRunList all = 1; TestRun saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. |
| `TestRun` | `string id = 1`, `string repository_id = 2`, `optional string project_id = 3`, `optional string agent_id = 4`, `TestScope scope = 5`, `optional string commit = 6`, `string tree_id = 7`, `bool with_changes = 8`, `TestRunState state = 9`, `google.protobuf.Timestamp created_at = 10`, `google.protobuf.Timestamp finished_at = 11`, `uint32 items = 12`, `uint32 items_done = 13`, `uint32 items_failed = 14`, `uint64 test_milliseconds = 15`, `uint64 wall_milliseconds = 16`, `repeated TestLeg legs = 17`, `string definition_sha256 = 18` and `bool definition_differs = 19`. `TestScope` mirrors the link's values. |
| `TestLeg` and `TestPart` | `TestLeg` has `string suite_key = 1`, `string os = 2`, `TestLegState state = 3`, `repeated TestNeed unmet = 4`, `repeated TestPart parts = 5`, `uint32 items = 6`, `uint32 items_failed = 7`, `uint64 test_milliseconds = 8` and `optional uint64 suite_budget_milliseconds = 9`. `TestNeed` has `TestNeedKind kind = 1` and `string value = 2`. `TestPart` has `string id = 1`, `string client_id = 2`, `TestPartState state = 3`, `uint32 items = 4`, `uint32 items_done = 5`, `uint64 planned_milliseconds = 6`, `optional uint32 prepare_milliseconds = 7` and `optional uint64 wall_milliseconds = 8`. |
| Enums | `TestRunState`: `QUEUED`, `RUNNING`, `PASSED`, `FAILED`, `OVER_BUDGET`, `NO_MACHINE_FITS`, `STOPPED`, `ERRORED`. `TestLegState`: `WAITING`, `LISTING`, `RUNNING`, `PASSED`, `FAILED`, `OVER_BUDGET`, `NO_MACHINE_FITS`, `NOT_AFFECTED`, `STOPPED`, `ERRORED`. `TestPartState`: `QUEUED`, `PREPARING`, `RUNNING`, `FINISHED`, `MOVED`, `ERRORED`. `TestNeedKind`: `OS`, `ARCH`, `TOOL`, `MEMORY`, `PROCESSORS`, `ONLINE`. Each has its unspecified value at zero and its type's name as the prefix. |
| `GetTestRun(GetTestRunRequest) returns (GetTestRunResponse)` | The request has `string run_id = 1`. The response has `TestRun run = 1`, `repeated TestResult failed = 2`, `repeated TestResult over_budget = 3` and `repeated TestResult slowest = 4`, the 20 slowest. `TestResult` has `string suite_key = 1`, `string os = 2`, `string item = 3`, `TestResultOutcome outcome = 4`, `uint32 duration_milliseconds = 5`, `optional uint32 budget_milliseconds = 6`, `optional string output = 7` and `string client_id = 8`. `TestResultOutcome` mirrors `TestItemOutcome`. |
| `ListTestResults(ListTestResultsRequest) returns (ListTestResultsResponse)` | The request has `string run_id = 1`, `uint32 page_size = 2` and `string page_token = 3`. The response has `repeated TestResult results = 1` and `string next_page_token = 2`. The page size defaults to 200 and is at most 1,000. |
| `WatchTestBell(WatchTestBellRequest) returns (stream WatchTestBellResponse)` | The request is empty. The response has `repeated TestBellEntry entries = 1` and `FeedPosition position = 2`, sent whole on open and after each change. On 2026-12-02 the contract gave the response the shared watch shape that every `Watch` call of `lgtm.v1` must have: `oneof change { TestBellEntryList all = 1; TestBellEntry saved = 2; string removed_id = 3; }` and `FeedPosition position = 4`. The `removed_id` is the identifier of the proposal or run of an entry. `TestBellEntry` has `string repository_id = 1` and `oneof entry { TestProposal proposal = 2; TestRun failed_run = 3; }`, by rules 62 and 63. |
| `StartTestRun(StartTestRunRequest) returns (StartTestRunResponse)` | Sprint 2. The request has `string repository_id = 1` and `repeated string suites = 2`. The response has `TestRun run = 1`. |
| `StopTestRun(StopTestRunRequest) returns (StopTestRunResponse)` | The request has `string run_id = 1`. The response is empty. |
| `GetTestSettings(GetTestSettingsRequest) returns (GetTestSettingsResponse)` | The request has `string repository_id = 1`. The response has `optional string definition = 1`, `TestDefinitionSource source = 2`, `string definition_sha256 = 3`, `repeated TestProposal proposals = 4` and `repeated TestBudget budgets = 5`. `TestDefinitionSource` has `TEST_DEFINITION_SOURCE_UNSPECIFIED = 0`, then `FILE` and `PRESET`, with the prefix. `TestProposal` has `string id = 1`, `string definition = 2`, `string sha256 = 3`, `optional string error = 4`, `google.protobuf.Timestamp seen_at = 5` and `string run_id = 6`. |
| `TestBudget` | `string suite_key = 1`, `optional uint32 suite_budget_seconds = 2`, `uint32 test_budget_seconds = 3`, `repeated TestBudgetItem exceptions = 4`, `optional uint32 proposed_suite_budget_seconds = 5` and `optional string proposed_from_run_id = 6`. The two proposed fields are read-only, and `SetTestBudgets` ignores them. `TestBudgetItem` has `string item = 1` and `uint32 budget_seconds = 2`. |
| `DecideTestProposal(DecideTestProposalRequest) returns (DecideTestProposalResponse)` | The request has `string proposal_id = 1` and `bool approve = 2`. The response is empty. Approving a proposal with an error gets `failed_precondition`. |
| `SetTestBudgets(SetTestBudgetsRequest) returns (SetTestBudgetsResponse)` | The request has `string repository_id = 1` and `TestBudget budget = 2`. The response is empty. A budget of a test is 1 to 3,600 seconds, and of a suite 1 to 86,400 seconds. At most 200 exceptions. |
| `GetTestTrend(GetTestTrendRequest) returns (GetTestTrendResponse)` | Sprint 2. The request has `string repository_id = 1` and `string suite_key = 2`. The response has `repeated TestTrendPoint points = 1`, the last 30 finished runs of scope `all` that ran the suite. `TestTrendPoint` has `string run_id = 1`, `google.protobuf.Timestamp finished_at = 2`, `uint64 test_milliseconds = 3`, `uint64 wall_milliseconds = 4` and `TestLegState state = 5`. |
| `lgtm/v1/runners.proto` | The runner record, approval, invitation approval and role change carry `runs_agents`, `runs_tests` and `runs_previews`. Field 120 carries Preview. A role change with no role selected fails. |
| `lgtm/v1/work.proto`, `Task` | Add `optional string test_run_id` [35], the run that let the task complete. |

Errors: an unknown run, proposal or repository gets `not_found`. A definition that is not valid in a proposal is stored with its error, and is never sent to a runner.

## Work items

The items are built in three sprints.
Shared files are limited to the named additions. All other files belong only to the row that names them.

### Sprint 1: a test run on a testing machine

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-tests-contract | Contract | The link and public messages of all three sprints, and the generated code. | `src/contracts/proto/lgtm/link/v1/tests.proto` (new), `src/contracts/proto/lgtm/link/v1/{link,commands,events,tools}.proto` (the listed additions), `src/contracts/proto/lgtm/v1/tests.proto` (new), `src/contracts/proto/lgtm/v1/{clients,work}.proto` (the listed additions), `src/contracts/gen/go/lgtm/link/v1/{tests,link,commands,events,tools}.pb.go`, `src/contracts/gen/go/lgtm/link/v1/linkv1connect/link.connect.go`, `src/contracts/gen/go/lgtm/v1/{tests,clients,work}.pb.go`, `src/contracts/gen/go/lgtm/v1/lgtmv1connect/{tests,clients}.connect.go`, `src/contracts/gen/lgtm/link/v1/{tests,link,commands,events,tools}_pb.{js,d.ts}`, `src/contracts/gen/lgtm/v1/{tests,clients,work}_pb.{js,d.ts}`, `src/contracts/testdata/golden/{commands,events,link-revision-4,work}.txt`, new `src/contracts/testdata/golden/tests.txt` and new `src/contracts/testing_client_test.go`. | The orchestrator's numbering. |
| s2-tests-client-source | Client | The snapshot of an agent's folder, the upload of a source, the interception of `run_tests` in the tool relay, the tree of a commit for `finish_task`, the tool definitions of `run_tests` and `read_test_run`, and the command `PackTestSource`. | New `src/client/internal/testsource/{snapshot,upload,markers,snapshot_test,upload_test}.go`. The interception only in `src/client/internal/runner/{tools,tools_socket}.go`. The source calls only in `src/client/internal/link/calls.go`. `PackTestSource` only in `src/client/internal/link/{commands,folder_command}.go`. | s2-tests-contract. |
| s2-tests-client-runner | Client | The roles in the standing, the processor type in the facts, the tools scan, and the runner: the jobs `ListTests` and `RunTestPart` with one part for each leg, the fetch and cache of sources, `prepare`, the kinds `go` and `command`, the pool, the database in memory, the loopback namespace, the memory cap of rules 64 to 66, budgets and the stop limit, results, `StopTestJob`, and the report of an interrupted job after a restart. | New `src/client/internal/testrun/{runner,job,source,prepare,environment,kind_go,kind_command,pool,budget,postgres,postgres_linux,postgres_darwin,loopback_linux,loopback_other,memory_cap_linux,memory_cap_other,tools_scan,runner_test,kind_go_test,pool_test,postgres_test,memory_cap_test}.go` and `src/client/internal/testrun/testdata/`. Roles and test commands only in `src/client/internal/link/{commands,session,report,filter,replay}.go`. The wiring and the test options only in `src/client/internal/app/client.go`. | s2-tests-contract. |
| s2-tests-server-runs | Server | Roles and slots of a machine, the processor type and tools, the refusals of rules 3 and 5, the sources and their sweep, the three link calls, definitions, proposals and budgets, runs with one part for each leg, the choice of a runner with checks before full runs in each queue, "No machine fits", results, the notice to the agent, the entries of the bell with `WatchTestBell`, the memory cap of each runner, `TestService` without the calls of sprint 2, and `run_tests` and `read_test_run`. | New `src/server/internal/testruns/{testruns,sources,definitions,budgets,runs,legs,results,notices,sweep,service,watch,tools,migrate,sources_test,definitions_test,runs_test,service_test}.go` and `src/server/internal/testruns/migrations/0001_test_runs.sql`. The calls only in a new `src/server/internal/link/sources.go` and in `src/server/internal/link/{unary,parts,inbox}.go`. Roles only in `src/server/internal/machines/{records,service,store,watch}.go` and a new `src/server/internal/machines/migrations/<next>_roles.sql`. The refusal of a machine without "Agents" only in `src/server/internal/projects/{operations,setup}.go`. Tool routing only in `src/server/internal/teams/tools.go`. Wiring only in `src/server/internal/app/start.go` and `src/server/internal/api/server.go`. | s2-tests-contract. |
| s2-tests-web | Website | The two switches in the approval dialog and on a machine's details, the slots, the processor type and tools of a machine, the project's Actions tab with real runs and a run's page, the repository's Tests view with the approved definition, proposals and budgets, "Waiting for tests", the bell's entries of a proposal and of a failed run of the owner, and "No memory cap" on a runner's row. | New `src/frontend/src/screens/tests.tsx`, `src/frontend/src/server/tests.ts`, `src/frontend/src/css/tests.css` and `src/frontend/e2e/testing-client.spec.ts`. Changes only in `src/frontend/src/{app.tsx,screens/service.tsx,screens/repo.tsx,screens/workflow.tsx,screens/chat.tsx,server/sync.ts,server/api.ts,texts/en.json}`. | s2-tests-contract. The browser checks wait for s2-tests-server-runs. |
| s2-tests-own-file | Stack | The test definition of this repository: the suite `go` on Linux and macOS with the race detector and PostgreSQL in `LGTM_TEST_POSTGRES`, the suite `web` of the kind `command` with `pnpm test` as one item, and the suite `browser` of the kind `command` with `network: "loopback"`, one item per spec file. | New `.lgtm/tests.json`. | s2-tests-contract. |
| s2-tests-paired-1 | Stack | Checks T1 to T6, T15 and T17 with the real server and two real clients, a scripted test program, the stand-in, and a browser. | New `src/linktest/{testing_client_fixture_test,testing_client_test}.go` and new `src/linktest/testdata/test-suite/main.go`. The tool call only in a new `src/linktest/testdata/stand-in/tests.go` and in `src/linktest/testdata/stand-in/main.go` for its dispatch. | Every other item of sprint 1. |

### Sprint 2: the pool

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-tests-server-pool | Server | The proposed suite budget of rules 32a to 32c. The plan of rule 51 over several runners, the item history, the move of a part from an offline runner, the scope `changed` for a run, the gate of `finish_task`, the run in the review brief, `StartTestRun` with `PackTestSource`, and `GetTestTrend`. | New `src/server/internal/testruns/{plan,history,moves,owner_runs,trend,plan_test,moves_test,gate_test}.go` and `src/server/internal/testruns/migrations/0002_pool.sql`. Pool changes only in `src/server/internal/testruns/{runs,legs,results,service,sweep}.go`. The gate only in `src/server/internal/board/tasks.go`, and the brief only in `src/server/internal/board/reviews.go`. The role texts only in `src/server/internal/teams/roles/shipped/{builder,test-writer,reviewer,lead}.md`. | Sprint 1. |
| s2-tests-client-pool | Client | Parts with named items in pages, the reuse of the lister's folder, "Missing", the changed paths and the selection of Go packages, the solo rerun, and the test option that overrides the reported operating system. | New `src/client/internal/testrun/{changed,changed_test,rerun,rerun_test}.go`. Pool changes only in `src/client/internal/testrun/{job,kind_go,kind_command,pool,runner}.go`, the changed paths only in `src/client/internal/testsource/snapshot.go`, the base commit only in `src/client/internal/runner/{runner,worktree}.go`, and the option only in `src/client/internal/app/client.go`. | Sprint 1. |
| s2-tests-web-pool | Website | The proposed suite budget with "Accept" in the Tests view. The parts of a leg with their machines and times, "Fails beside other tests", "Run all tests", the trend of the Tests view, and the test time and wall time beside a task's verdict. | New `src/frontend/e2e/testing-client-pool.spec.ts`. Changes only in `src/frontend/src/{screens/tests.tsx,server/tests.ts,css/tests.css,screens/workflow.tsx,server/work-records.ts,texts/en.json}`. | Sprint 1. The browser checks wait for s2-tests-server-pool. |
| s2-tests-paired-2 | Stack | Checks T7 to T13, T16 and T18 with three real clients and a browser. | New `src/linktest/testing_pool_test.go` and a new folder `src/linktest/testdata/go-suite/` with its own `go.mod` and three packages. Pool scripts only in `src/linktest/testdata/test-suite/main.go`. | Every other item of sprint 2. |

### Sprint 3: premade settings

| Item | Side | What it builds | Files it may edit | Waits for |
|---|---|---|---|---|
| s2-tests-presets | Server and client | The three shipped sets of rule 35, their choice by markers, the kinds `playwright` and `pytest`, and the display of a suite's set. | New `src/server/internal/testruns/{presets,presets_test}.go` and `src/server/internal/testruns/presets/{go,node-playwright,python}.json`. The choice only in `src/server/internal/testruns/definitions.go`. New `src/client/internal/testrun/{kind_playwright,kind_pytest,kinds_test}.go`, and the dispatch only in `src/client/internal/testrun/job.go`. The marker `go-darwin` only in `src/client/internal/testsource/markers.go`. The set's name only in `src/frontend/src/{screens/tests.tsx,texts/en.json}`. | Sprint 2. |
| s2-tests-paired-3 | Stack | Check T14 with stand-in programs named `pnpm`, `playwright` and `pytest` on the runner's search path. | New `src/linktest/testing_presets_test.go` and new `src/linktest/testdata/test-tools/main.go`. | s2-tests-presets. |

### Words on the screen

The builder of each website item keeps the mock's words, writes new sentences as labels and outcomes only, and lists them in its result for the owner to read afterwards, by the rule of 2026-11-30. The expected words are labels and outcomes only, with no instructions: "Agents", "Tests", "Test slots", "Processor", "Tools", "Tests", "Run all tests", "Stop", "With changes", "Changed", "All", "Waiting for a machine", "Listing", "Running", "Passed", "Failed", "Over budget", "No machine fits", "Not affected", "Stopped", "Errored", "Moved", "Fails beside other tests", "Stopped at the limit", "Missing", "Slowest tests", "Test time", "Wall time", "Budget of a test", "Budget of the suite", "Exceptions", "Proposal", "Approve", "Reject", "From the file", "Shipped settings for Go", "Waiting for tests", "No memory cap", "Ended at the memory cap", "Proposed budget", "Accept".

## How part 11 is proven done

Use the real server and clients against a test PostgreSQL database, with the stand-in agent, a scripted test program, and a browser where named.
The scripted test program `src/linktest/testdata/test-suite/` lists items and runs each one by a script: it sleeps, passes, fails, prints, reads its environment, connects to its database, or fails while another item holds a lock file.
No check waits for a real limit of the product: the offline time, the wait for a runner and the stop minimum are client and server options in the fixture.

| Check | Outcome | What is observed |
|---|---|---|
| T1 | A machine joined for tests only | The owner approves a machine with only "Tests". Its row shows the processor type, processors, memory, slots, and the tools of the fixture's search path. It runs no harness program at start. It is not offered in "Add repository", and a `MakeRepository` to it is refused. Turning "Agents" off for the agents' machine with a repository is refused. |
| T2 | A builder's check runs on the testing machine | The stand-in builder writes a file without a commit and calls `run_tests`. The Actions tab shows the run with the commit, "With changes" and the testing machine. The builder shows "Waiting for tests". The builder's machine starts no test process. The builder receives one message with the outcome and the slowest tests. The builder's index and `HEAD` are unchanged. A second run of the same tree sends no new source. |
| T3 | A database in memory | A suite with `services.postgres` reads its variable, connects, and finds `fsync` off and its data folder on a memory file system. After the part, no container or folder of it remains. |
| T4 | Budgets and the slowest tests | The owner sets a budget of a test of 1 second with an exception of 5 seconds for one item. An item of 2 seconds makes the run "Over budget" and is named. The excepted item of 3 seconds is not. An item that runs past the stop limit ends "Stopped at the limit". The run's page lists the slowest tests with their times. No tool of an agent sets a budget, and a file with a key `budget` becomes a proposal with its error. |
| T5 | No machine fits, by name | A leg `macos` and a leg that needs the tool `cargo` end "No machine fits", with "macOS" and "cargo". The suite on Linux runs and passes. The run ends "No machine fits". |
| T6 | The definition waits for the owner | The builder replaces the `run` command with `true`. The run uses the approved definition, fails on the failing item, and the Tests view shows the proposal. After "Approve", the next run uses the new file. After "Reject", the proposal is gone. |
| T7 | One run over three machines | A suite of 60 scripted items runs twice. The second run has a part on each of three runners, their planned times differ by at most 20 percent, and its wall time is less than half of a run on one runner. |
| T8 | A macOS leg goes to a macOS runner | A runner that reports macOS through the fixture's option receives only the leg `macos`. The two Linux runners receive only the leg `linux`. |
| T9 | A runner goes away | One runner's client stops in the middle of its part. After the offline time, its items without a result run on another runner, and the run passes. When the client returns, its late results change nothing. |
| T10 | Only the affected tests | In `testdata/go-suite`, a change in package `a` runs `a` and `b`, which imports it, and not `c`. A change in `go.mod` runs all three. A change outside `paths` makes the leg "Not affected". |
| T11 | The gate and the time beside the verdict | `finish_task` with a commit and no passed run is refused with `TESTS_NOT_PASSED`. A passed run of uncommitted changes, then a commit of exactly those changes, lets the task complete. The task shows the run's test time and wall time beside the verdict, and the trend shows the run. |
| T12 | The owner's full run | "Run all tests" makes a run of scope "All" on the head of the base branch. The main checkout is unchanged. |
| T13 | A test that fails beside others | An item that fails while another item holds the lock, and passes alone, ends "Fails beside other tests". |
| T15 | Checks before full runs | One runner holds a long part. The stand-in owner starts a full run through the fixture's call, and then an agent calls `run_tests`. When the long part ends, the runner's next job belongs to the agent's check. The long part was not stopped. |
| T16 | The bell | A builder's change to `.lgtm/tests.json` puts a proposal on the bell, which leaves it after "Reject". A full run of the owner that fails puts an entry on the bell. A later passing full run of the owner removes it. A failed run of an agent puts nothing on the bell. |
| T17 | A cap of memory | A runner with a systemd user session runs a part whose scripted item allocates past the slice's `MemoryMax`, set small by a client option. The item fails with "Ended at the memory cap", and the other items of the part pass. A runner without a session reports no cap, and its row shows "No memory cap". |
| T18 | A proposed budget | A suite without a budget has items of 40 seconds in all in the owner's first full run. The Tests view shows a proposed budget of 60 seconds with "Accept", and a second full run that would exceed it is not "Over budget". After "Accept", the budget is 60 seconds, the proposal is gone, and a slower run ends "Over budget". A suite that failed in its first full run gets no proposal. |
| T14 | Premade settings | Three repositories without a file, one with `go.mod` and a `_darwin.go` file, one with Playwright and `pnpm-lock.yaml`, and one with `pyproject.toml` and `uv.lock`, each run the shipped suites. The runners' journals show the expected commands, and the Go repository's run has a leg `macos`. |

### Checks with real machines

These run once, by the orchestrator, after sprint 2.

- **This repository on the pool.** The remote test computer and the Mac Mini join as testing machines. A builder of this repository calls `run_tests` with the scope "all". The run's wall time is recorded beside today's run of `scripts/go-test-pool.sh` on one host. The leg `macos` of the suite `go` runs on the Mac Mini.
- **The memory disk on macOS.** The Mac Mini runs a suite with PostgreSQL without Docker. If a user cannot make the memory disk there, the runner reports PostgreSQL as missing on macOS without Docker, and the result is written into `docs/issues.md`.

## What this part leaves

- The Actions view of part 9 keeps its other kinds of action. This part fills the test runs of the checklist lines "See the failed-full-run indicator", "Run a check, build, or full test action and see it progress", and "Inspect run outcomes, commit, timing, test counts, jobs, steps, and logs" (choice 11).
- The build loop's other steps of stage 1 stay with the lead: the frozen-test script, the risky tests on a temporary branch, and the nightly run.
- A desktop client, named in the same entry of the features list, has no design.

## Additions for the owner's yes

None of these is in a work item.
On 2026-12-02 the owner made three additions rules of this design: checks of agents before full runs in each runner's queue (rule 40), the bell entries of a new proposal and of a failed run that the owner started (rules 62 and 63), and a cap of memory for each run (rules 64 to 66). After an explanation, the owner made a suite budget proposed from the first full run a rule too (rules 32a to 32c). The owner decided that a failed part's folder is not kept for inspection, so it is not built.

- Later, by the owner's answer of 2026-12-02: a source sent as the difference from a tree that the server already holds, so that a check of a small change sends kilobytes instead of the whole archive. The owner finds it fitting but easy to get wrong.
- Later, to build, by the owner's answer of 2026-12-02: a comment beside a single test that names what it needs, such as macOS, so that a suite need not be split by hand. The owner sees it as working like `runs-on` of GitHub Actions, which sends a job to a kind of machine: a test marked for macOS runs on a Mac runner.
- Later, by the owner's answer of 2026-12-02: a speed factor for each machine in the plan, learned from the same items on different machines.
- Later, to build, by the owner's answer of 2026-12-02: tests that fail at random, found from the history of their outcomes. It is kept as a later item to build, not dropped.

## Choices taken

Each earlier choice is now decided. "Mock" means the website mock decides it, by the owner's decision of 2026-12-02. "Detail" means it is a choice of how to build, taken with its default.

1. **The testing client is the test runner of the features list.** Detail.
2. **A role, not a program of its own,** the role "Tests" of `lgtm-client`. Detail.
3. **The approval dialog selects all three roles by default.** Preview follows Agents until the owner changes Preview explicitly. The upgrade gives Preview to existing agent runners and open invitations that include Agents. An approved machine gets a new state revision so that a connected runner applies the change.
4. **The source is an archive of a Git tree, kept in PostgreSQL for 48 hours.** Detail.
5. **A run uses the approved definition,** and an agent's change to `.lgtm/tests.json` is a proposal. Detail.
6. **A suite's budget is a test time, with no default,** and a test's budget is 20 seconds. Detail. Owner, 2026-12-02: the first full run proposes a suite budget, which applies only after "Accept".
7. **The plan splits by item,** with the medians of the last five runs. Detail.
8. **The gate holds a build task** while the switch `tests` is on. Mock: "Runs the tests of one task after its builder commits." and "A merge needs a passing report." of the workflow settings.
9. **A failed test runs once more alone,** at most 10 in a part. Detail.
10. **"Changed" starts at the worktree's start commit.** Detail.
11. **Test runs appear in the project's Actions tab and the repository's Tests view now.** Detail.
12. **No sandbox for test processes in this part.** Detail.
13. **A runner offline for 60 seconds loses its part, and a leg waits 15 minutes for a fitting runner.** Detail.
14. **The shipped settings apply without the owner's approval.** Detail.
15. **Checks of agents come before full runs** in each runner's queue, and a started job is never stopped. Owner, 2026-12-02 (rule 40).
16. **A proposal and a failed run of the owner reach the bell.** Owner, 2026-12-02. Detail: a failed run stays 24 hours or until a later run of the owner passes.
17. **Each run has a cap of memory on Linux** through a systemd user slice, as `scripts/remote.sh` has. Owner, 2026-12-02. Detail: the runner's memory minus 2 gibibytes, or 80 percent of it.
