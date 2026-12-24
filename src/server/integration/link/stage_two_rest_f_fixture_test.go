package linktest

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
	"google.golang.org/protobuf/encoding/protojson"
)

// The paired checks F1 to F5 of sprint F, Actions, of docs/specs/2026-12-02-rest-of-the-website-design.md.
// They run the real server and the real runner against a real PostgreSQL, with the stand-in harness, a real
// Git, and the pinned agent runner of GitHub Actions files on the host. The runner finds the agent supervisor on the search
// path of the test process, as it does on a machine; no harness of the host is reachable from the agents.
//
// The checks choose these readings of the design:
//   - The repository holds the four action files of testdata/actions. A step of check.yml waits for a
//     release file in the isolated reports directory when requested, so that a check reads a step that runs.
//   - "Open in Files" is a read of the action file's path through FileService in the same checkout.
//   - The failed-full-run mark, the runs of one action, and the current checks of Status are drawn by the
//     website from WatchActionRuns. These checks observe the runs that the website derives them from, by the
//     website's rules in src/client/ui/src/server/actions.ts.
//   - ActionRun has no field for who started a run. The checks read the server's record of the starter.
//   - "A runner that never takes the run" is a RunAction whose checkout the runner does not hold: the relay
//     rewrites the command's checkout, so the runner refuses it at once. A command that only expires would
//     take its whole life of 2 minutes.

const (
	restFCheck  = ".github/workflows/check.yml"
	restFFull   = ".github/workflows/full.yml"
	restFMatrix = ".github/workflows/matrix.yml"
	restFSlow   = ".github/workflows/slow.yml"
	// restFPinned is the release of the agent supervisor that the runner requires.
	restFPinned = "act version 0.2.82"
	// restFRunWait bounds the wait for one run. A run of the pinned runner takes about a second; a loaded
	// host and a queue of runs on the machine take longer.
	restFRunWait = 90 * time.Second
)

// restFFixture is the fixture of Files and Git with the runner of actions on the agents' search path, the
// four action files committed in the repository, and the Actions service of the website.
type restFFixture struct {
	*restAFixture
	actions lgtmv1connect.ActionServiceClient
	home    string
	// untaken names an action file whose RunAction the relay sends with a checkout that the runner
	// does not hold.
	untaken atomic.Pointer[string]
}

// restFRequireRunner fails the check when the host lacks the pinned runner. A run on such a host errors by
// design, so the checks of runs cannot hold there.
func restFRequireRunner(t *testing.T) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "act", "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != restFPinned {
		t.Fatalf("The host has no runner of actions of the pinned release (%q, %v).", strings.TrimSpace(string(out)), err)
	}
}

// restFNodeFolder returns a private folder that holds only a copy of the host's Node.js, or nothing
// without one. Node's own folder can also hold real harnesses, which the runner's scan would start.
func restFNodeFolder(t *testing.T, home string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		return ""
	}
	if node, err = filepath.Abs(node); err != nil {
		t.Fatal(err)
	}
	// JobToolFolders mounts a private bin directory under the fixture home.
	// A link outside that mount would be dangling inside the action sandbox.
	dir := filepath.Join(home, "runtime", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(node)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(dir, "node"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(dst, src)
	if err := errors.Join(copyErr, dst.Close()); err != nil {
		t.Fatal(err)
	}
	return dir
}

// newRestFFixture starts the server and the runner as the fixture of Files and Git does. The agents'
// search path also holds the system's folders, because a step runs bash and Git.
func newRestFFixture(t *testing.T, withAgents bool) *restFFixture {
	return newRestFFixtureNode(t, withAgents, true)
}

// newRestFFixtureNode leaves Node.js off the runner's search path when withNode is false, so a
// JavaScript action finds no node.
func newRestFFixtureNode(t *testing.T, withAgents, withNode bool) *restFFixture {
	t.Helper()
	requirePostgres(t)
	f := &restFFixture{}
	life := &lifecycleFixture{arrivals: make(chan *relayLeg, 16), written: make(map[string]bool)}
	life.server = startPairedServer(t, servertest.Options{Password: fixturePassword})
	life.page = life.server.Clients(t)
	life.projects = projectService(life.server)
	httpClient := copyProjectHTTPClient(life.server.HTTPClient)
	life.agents = lgtmv1connect.NewAgentServiceClient(httpClient, life.server.URL)
	wire := startRestARelay(t, life.server.Link(), func(ctx context.Context, frame *linkv1.OpenResponse) bool {
		if run := frame.GetCommand().GetRunAction(); run != nil {
			if file := f.untaken.Load(); file != nil && run.GetFile() == *file {
				run.CheckoutPath = filepath.Join(f.home, "no-such-checkout")
			}
		}
		return life.beforeReply(ctx, frame)
	})
	life.relay = wire.relay
	life.collectLegs(t)
	logs := new(diagnostics)
	life.opts = newClient(t, logs)
	life.id = join(t, life.page, life.opts, wire.address)
	home := life.opts.Getenv("HOME")
	f.home = home
	life.root = filepath.Join(home, "repositories")
	if err := os.Mkdir(life.root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeItemSevenSettings(t, life.opts.StateDir, life.root, 4)

	seven := &sprintSevenFixture{sprintSixFixture: &sprintSixFixture{lifecycleFixture: life},
		startCommands: make(map[string]*linkv1.StartAgent)}
	// Keep the agent adapter synthetic even in the Actions-only fixture.
	// JobSandboxProgram still runs the system sandbox for each action.
	life.opts.Runner = &runnertest.RunnerFixture{}
	if withAgents {
		installVersionProbe(t, &life.opts)
		life.scripts = filepath.Join(home, "scripts")
		life.markers = filepath.Join(home, "markers")
		for _, dir := range []string{life.scripts, life.markers} {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		seven.writeDescription(t, true)
		life.tools = sprintSixTools(t, life.scripts, nil)
		attachSprintFiveRunner(&life.opts, life.tools)
		life.scenario = seven.scenario
		life.log = startLifecycleAgentLog(t, life.agents)
		t.Cleanup(func() { life.cleanupGroups(t) })
		life.db = openObserver(t, life.server)
		t.Cleanup(func() { restFExplain(t, logs, life) })
	}
	// The fixture's harness stays the only harness on the search path; the system's folders hold none.
	// A JavaScript action of a step needs Node.js, which the path reaches through a folder of its own.
	getenv := life.opts.Getenv
	system := "/usr/bin:/bin"
	if withNode {
		if node := restFNodeFolder(t, home); node != "" {
			system = node + ":" + system
		}
	}
	life.opts.Getenv = func(name string) string {
		if name != "PATH" {
			return getenv(name)
		}
		if bin := getenv("PATH"); bin != "" {
			return bin + ":" + system
		}
		return system
	}
	approve(t, life.page, life.id, "Actions machine")
	life.run = startRunner(t, life.opts)
	life.leg = life.nextWelcomed(t, "the Actions machine's Welcome")
	f.restAFixture = &restAFixture{
		sprintSevenFixture: seven, wire: wire,
		files: lgtmv1connect.NewFileServiceClient(httpClient, life.server.URL),
		git:   lgtmv1connect.NewGitServiceClient(httpClient, life.server.URL),
		work: &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: seven,
			work: lgtmv1connect.NewWorkServiceClient(httpClient, life.server.URL)}},
	}
	f.actions = lgtmv1connect.NewActionServiceClient(httpClient, life.server.URL)
	f.waitService(t)
	waitForClient(t, life.page, life.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	checkout, _, _ := gitCheckout(t)
	life.checkout = filepath.Join(life.root, "checkout")
	if err := os.Rename(checkout, life.checkout); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, life.checkout, "config", "user.name", "Fixture")
	sprintSevenGit(t, life.checkout, "config", "user.email", "fixture@example.invalid")
	if err := os.CopyFS(life.checkout, os.DirFS(filepath.Join("testdata", "actions"))); err != nil {
		t.Fatalf("Could not copy the action files into the repository: %v.", err)
	}
	sprintNineCommit(t, life.checkout, "Add the action files")
	sprintSevenGit(t, life.checkout, "branch", "work")
	reply := f.addCheckout(t, life.checkout)
	life.repositoryID = reply.GetRepository().GetId()
	if withAgents {
		configureGovernedLead(t, seven.sprintSixFixture, true)
	}
	f.main = &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: reply.GetFolder().GetId()}}
	return f
}

// restFTestdata reads a file of testdata/actions.
func restFTestdata(t *testing.T, path string) string {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(filepath.Join("testdata", "actions")), path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// project creates a work project with a merge target, and returns it with its lead and the lead's start.
func (f *restFFixture) project(t *testing.T, goal string, kind webv1.ProjectKind, target *string) (projectID, leadID, startID string) {
	t.Helper()
	f.waitChoice(t)
	waitFor(t, 45*time.Second, "the machine to accept the project", func() bool {
		reply, err := f.projects.CreateProject(t.Context(), s1RepoKeyed(&webv1.CreateProjectRequest{
			RunnerId: f.id, RepositoryId: f.repositoryID, Goal: goal, Harness: "claude", Kind: kind, MergeTarget: target,
		}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a project that should start (%s: %v).", connect.CodeOf(err), err)
		}
		projectID, leadID = reply.Msg.GetProjectId(), reply.Msg.GetLeadAgentId()
		return true
	})
	startID, _ = f.startAgentOf(t, leadID)
	return projectID, leadID, startID
}

// worktree waits until the agent's record names its worktree, also while it works, and returns the path.
func (f *restFFixture) worktree(t *testing.T, agentID string) string {
	t.Helper()
	return f.log.wait(t, sprintSixWait, "the agent's worktree on its record", agentID, func(agent *webv1.Agent) bool {
		return agent.GetWorktreePath() != ""
	}).GetWorktreePath()
}

// roles names the project's check and full run, and turns the nightly full run off, so that no run of the
// night starts while a check runs.
func (f *restFFixture) roles(t *testing.T, projectID, check, full string) {
	t.Helper()
	settings := &webv1.ProjectSettings{AutoMergeFix: true, NightlyFullRun: false}
	if check != "" {
		settings.CheckAction = &check
	}
	if full != "" {
		settings.FullRunAction = &full
	}
	if _, err := f.projects.SetProjectSettings(t.Context(), s1RepoKeyed(&webv1.SetProjectSettingsRequest{
		ProjectId: projectID, Settings: settings,
	})); err != nil {
		t.Fatalf("Could not name the project's check and full run: %v.", err)
	}
}

// list lists the action files of a project or a repository.
func (f *restFFixture) list(t *testing.T, request *webv1.ListActionsRequest) []*webv1.ActionFile {
	t.Helper()
	return restARPC(t, "list the action files", f.actions.ListActions, request).GetActions()
}

// run asks for a run of an action file, as the owner's "Run action" does.
func (f *restFFixture) run(t *testing.T, request *webv1.RunActionRequest) *webv1.ActionRun {
	t.Helper()
	request.WorkflowSha256 = f.approveWorkflow(t, request.GetProjectId(), request.GetRepositoryId(), request.GetPath())
	response, err := f.actions.RunAction(t.Context(), s1RepoKeyed(request))
	if err != nil {
		t.Fatalf("Could not run %s: %v.", request.GetPath(), err)
	}
	if response.Msg.GetRun().GetId() == "" {
		t.Fatalf("RunAction of %s returned no run.", request.GetPath())
	}
	return response.Msg.GetRun()
}

// restFRuns is a watch of the runs of a project or a repository.
type restFRuns struct {
	watch *itemSevenWatch[*webv1.ActionRun]
}

func (f *restFFixture) watchRuns(t *testing.T, request *webv1.WatchActionRunsRequest) *restFRuns {
	t.Helper()
	return &restFRuns{watch: startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchActionRunsResponse], error) {
			return f.actions.WatchActionRuns(ctx, connect.NewRequest(&webv1.WatchActionRunsRequest{
				ProjectId: request.GetProjectId(), RepositoryId: request.GetRepositoryId(),
			}))
		},
		func(r *webv1.WatchActionRunsResponse) ([]*webv1.ActionRun, *webv1.ActionRun, string, bool) {
			return r.GetAll().GetRuns(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.ActionRun).GetId)}
}

// wait waits until a run that matches shows in the watch, and returns it.
func (r *restFRuns) wait(t *testing.T, what string, match func(*webv1.ActionRun) bool) *webv1.ActionRun {
	t.Helper()
	for deadline := time.Now().Add(fixtureWait(t, restFRunWait)); ; time.Sleep(50 * time.Millisecond) {
		for _, run := range r.watch.all() {
			if match(run) {
				return run
			}
		}
		if time.Now().After(deadline) || t.Context().Err() != nil {
			break
		}
	}
	var seen []string
	for _, run := range r.watch.all() {
		seen = append(seen, protojson.Format(run))
	}
	t.Fatalf("Timed out waiting for %s. The watch shows the runs:\n%s", what, strings.Join(seen, "\n"))
	return nil
}

// ended waits until the run ended, and returns it.
func (r *restFRuns) ended(t *testing.T, runID string) *webv1.ActionRun {
	t.Helper()
	return r.wait(t, "the run "+runID+" to end", func(run *webv1.ActionRun) bool {
		return run.GetId() == runID && run.GetEndedAt() != nil && run.GetState() >= webv1.RunState_RUN_STATE_PASSED
	})
}

// stepLog reads the whole log of a step, in parts.
func (f *restFFixture) stepLog(t *testing.T, runID string, job, step int) string {
	t.Helper()
	var text strings.Builder
	for offset := uint64(0); ; {
		reply := restARPC(t, "read the log of a step", f.actions.ReadActionLog,
			&webv1.ReadActionLogRequest{RunId: runID, Job: uint32(job), Step: uint32(step), Offset: offset})
		if reply.GetGone() {
			t.Errorf("The log of step %d of job %d of the run %s is gone.", step, job, runID)
		}
		text.Write(reply.GetData())
		offset += uint64(len(reply.GetData()))
		if len(reply.GetData()) == 0 || offset >= reply.GetSize() {
			return text.String()
		}
	}
}

// waitLog waits until a step's log holds a text.
func (f *restFFixture) waitLog(t *testing.T, runID string, job, step int, text string) string {
	t.Helper()
	var log string
	waitFor(t, restFRunWait, "the log to show "+text, func() bool {
		log = f.stepLog(t, runID, job, step)
		return strings.Contains(log, text)
	})
	return log
}

func (f *restFFixture) report(runID, name string) string {
	return filepath.Join(f.opts.StateDir, "action-runs", runID, "reports", name)
}

func (f *restFFixture) release(t *testing.T, runID string) {
	t.Helper()
	if err := os.WriteFile(f.report(runID, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// starter reads the server's record of who started a run.
func (f *restFFixture) starter(t *testing.T, runID string) (starter, agentID, trigger string) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	if err := f.db.QueryRow(ctx, `SELECT starter, coalesce(starter_agent_id, ''), coalesce(trigger, '') FROM action_runs WHERE id = $1`,
		runID).Scan(&starter, &agentID, &trigger); err != nil {
		t.Fatalf("Could not read the starter of the run %s: %v.", runID, err)
	}
	return starter, agentID, trigger
}

// restFStep finds a step of a run's job by its name.
func restFStep(t *testing.T, run *webv1.ActionRun, job int, name string) int {
	t.Helper()
	if job >= len(run.GetJobs()) {
		t.Fatalf("The run %s has %d jobs, want job %d.", run.GetId(), len(run.GetJobs()), job)
	}
	index := slices.IndexFunc(run.GetJobs()[job].GetSteps(), func(step *webv1.RunStep) bool { return step.GetName() == name })
	if index < 0 {
		t.Fatalf("The job %d of the run %s has no step %q: %v.", job, run.GetId(), name, run.GetJobs()[job].GetSteps())
	}
	return index
}

// restFHead returns the commit and the branch of a checkout.
func restFHead(t *testing.T, checkout string) (commit, branch string) {
	t.Helper()
	return sprintSevenGit(t, checkout, "rev-parse", "HEAD"), sprintSevenGit(t, checkout, "rev-parse", "--abbrev-ref", "HEAD")
}

// A sandbox process has a different process identifier on the host. Keep an
// open handle to its lock so removal of the scratch directory cannot fake exit.
func (f *restFFixture) waitForProcess(t *testing.T, runID, name string) func() {
	t.Helper()
	var file *os.File
	waitFor(t, restFRunWait, "the step to lock "+name, func() bool {
		handle, err := os.Open(f.report(runID, name))
		if err != nil {
			return false
		}
		if errors.Is(syscall.Flock(int(handle.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
			file = handle
			return true
		}
		handle.Close()
		return false
	})
	t.Cleanup(func() { file.Close() })
	return func() {
		t.Helper()
		waitFor(t, 20*time.Second, name+" to end", func() bool {
			return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
		})
	}
}

// restFExplain logs, for a failed check, what the runner said and what the server holds of the
// commands and runs of actions.
func restFExplain(t *testing.T, logs *diagnostics, life *lifecycleFixture) {
	if !t.Failed() {
		return
	}
	logs.mu.Lock()
	for _, entry := range logs.entries {
		t.Logf("The runner logged %q %q %q.", entry.Message, entry.Code, entry.Remedy)
	}
	logs.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), fixtureWait(t, 5*time.Second))
	defer cancel()
	for _, query := range []string{
		`SELECT action || ' ' || coalesce(outcome, '-') || ' ' || dispatched::text FROM link_commands WHERE action LIKE '%action%' ORDER BY seq`,
		`SELECT id || ' ' || state::text || ' sent=' || sent::text || ' ' || coalesce(reason, '') FROM action_runs ORDER BY created_at`,
	} {
		rows, err := life.db.Query(ctx, query)
		if err != nil {
			t.Logf("The observer could not read %q: %v.", query, err)
			continue
		}
		for rows.Next() {
			var line string
			if rows.Scan(&line) == nil {
				t.Logf("The server holds: %s", line)
			}
		}
		rows.Close()
	}
}
