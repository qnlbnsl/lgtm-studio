package actions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	fixtureDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	desk          = "0190a000-0000-7000-8000-0000000000aa"
	laptop        = "0190a000-0000-7000-8000-0000000000bb"
	lead          = "0190a000-0000-7000-8000-000000000001"
	worker        = "0190a000-0000-7000-8000-000000000002"
	headOne       = "1111111111111111111111111111111111111111"
	headTwo       = "2222222222222222222222222222222222222222"
	merged        = "3333333333333333333333333333333333333333"
	fullPath      = ".github/workflows/full-run.yml"
	checkYml      = ".github/workflows/check.yml"
	buildYml      = ".github/workflows/build.yml"
	nightYml      = ".github/workflows/nightly.yml"
)

// fakeLink stands in for Link's commands and the hub of service streams. The machines hold the
// four action files of the mock's actions-data.ts.
type fakeLink struct {
	mu       sync.Mutex
	commands []sentCommand
	head     string
	notices  []string
	// files replaces the four files of a listing when it is set, and listErr fails a listing.
	files    []*linkv1.ActionFile
	listErr  error
	listings []string
}

type sentCommand struct {
	machineID string
	command   *linkv1.Command
}

func (f *fakeLink) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, action *linkv1.Command, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, sentCommand{machineID, action})
	return "c", nil
}

func (f *fakeLink) Online(string) bool { return true }

func (f *fakeLink) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := &linkv1.CallReply{CallId: req.Call.GetCallId()}
	var data []byte
	switch kind := req.Call.GetKind().(type) {
	case *linkv1.MachineCall_ListActions:
		f.listings = append(f.listings, req.Call.GetCheckoutPath())
		if f.listErr != nil {
			return machinecalls.Result{}, f.listErr
		}
		if f.files != nil {
			reply.Result = &linkv1.CallReply_ListActions{ListActions: &linkv1.ListActionsReply{Actions: f.files}}
			break
		}
		file := func(path, name string, lines ...string) *linkv1.ActionFile {
			return &linkv1.ActionFile{Path: path, Name: name, TriggerLines: lines, WorkflowSha256: fixtureDigest}
		}
		reply.Result = &linkv1.CallReply_ListActions{ListActions: &linkv1.ListActionsReply{Actions: []*linkv1.ActionFile{
			file(fullPath, "Full run", "pull_request:", "  branches: [main]"),
			file(checkYml, "Check", "push:", "  branches-ignore: [main]"),
			file(nightYml, "Nightly", "schedule:", "  - cron: '0 2 * * *'"),
			file(buildYml, "Build", "push:", "  branches: [main]"),
		}}}
	case *linkv1.MachineCall_GitStatus:
		reply.Result = &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Head: f.head}}
	case *linkv1.MachineCall_GitDiffStat:
		if kind.GitDiffStat.GetBaseRef() != "main" || kind.GitDiffStat.GetHeadRef() != f.head {
			return machinecalls.Result{}, errors.New("unexpected refs")
		}
		reply.Result = &linkv1.CallReply_GitDiffStat{GitDiffStat: &linkv1.GitDiffStatReply{Files: 3, Added: 40, Deleted: 7}}
	case *linkv1.MachineCall_ReadActionLog:
		if kind.ReadActionLog.GetStep() == 9 {
			reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}}
			break
		}
		reply.Result = &linkv1.CallReply_ReadActionLog{ReadActionLog: &linkv1.FileInfo{Size: 11}}
		data = []byte("ok 1 passed")[kind.ReadActionLog.GetOffset():]
	default:
		return machinecalls.Result{}, errors.New("unexpected call")
	}
	return machinecalls.Result{Reply: reply, Data: data}, nil
}

func (f *fakeLink) sent() []sentCommand {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentCommand(nil), f.commands...)
}

type fixture struct {
	t    *testing.T
	db   *store.Store
	link *fakeLink
	part *Part
	now  time.Time
}

// newFixture holds project p1 of repository r1, whose lead works on the desk in its worktree on
// branch lgtm/shop with merge target main and a worker; r1's main checkout is on the laptop. The
// project's check is check.yml and its full run full-run.yml.
func newFixture(t *testing.T) *fixture {
	db := migrated.NewStore(t, "actions", Migrations())
	statements := []string{`
CREATE TABLE repositories (id text PRIMARY KEY, main_branch text NOT NULL, name text NOT NULL DEFAULT 'shop', remote text);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL,
    resolved_path text NOT NULL, first_commit text, root_commits text[] NOT NULL DEFAULT '{}');
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, lead_agent_id text NOT NULL,
    kind text NOT NULL DEFAULT 'work', folder_id text, machine_id text,
    merge_target text, archived boolean NOT NULL DEFAULT false, deleted boolean NOT NULL DEFAULT false,
    check_action text, full_run_action text, nightly_full_run boolean NOT NULL DEFAULT true);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, branch text, worktree_path text);
CREATE TABLE project_merges (project_id text PRIMARY KEY, state text NOT NULL, target text NOT NULL,
    merge_commit text, requested_at timestamptz NOT NULL, merged_at timestamptz);
CREATE TABLE review_series (id text PRIMARY KEY, project_id text NOT NULL, sprint_id text NOT NULL, kind integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE TABLE tasks (id text PRIMARY KEY, series_id text, round integer, number integer NOT NULL, verdict integer, grade integer);
INSERT INTO repositories VALUES ('r1', 'main');
INSERT INTO projects (id, repository_id, lead_agent_id, merge_target, check_action, full_run_action)
VALUES ('p1', 'r1', '` + lead + `', 'main', '` + checkYml + `', '` + fullPath + `')`,
		`INSERT INTO agents VALUES ($1, 'p1', $3, 'lgtm/shop', '/work/trees/lead'), ($2, 'p1', $3, 'lgtm/shop-w1', '/work/trees/w1')`,
		`INSERT INTO repository_folders VALUES ('f1', 'r1', $1, '/work/shop')`,
	}
	args := [][]any{nil, {lead, worker, desk}, {laptop}}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		for i, sql := range statements {
			if _, err := tx.Exec(ctx, sql, args[i]...); err != nil {
				return err
			}
		}
		for _, path := range []string{fullPath, checkYml, buildYml, nightYml} {
			if _, err := tx.Exec(ctx, "INSERT INTO action_approvals VALUES ('r1',$1,$2)", path, fixtureDigest); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	f := &fixture{t: t, db: db, link: &fakeLink{head: headOne}, now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	f.part = New(Options{Store: db, Commands: f.link, Limits: Limits{Location: time.UTC, Now: func() time.Time { return f.now }}})
	f.part.SetMachines(f.link)
	f.part.SetNotice(func(_ context.Context, _ *store.Tx, machineID, agentID, text string) error {
		f.link.mu.Lock()
		defer f.link.mu.Unlock()
		f.link.notices = append(f.link.notices, machineID+" "+agentID+" "+text)
		return nil
	})
	return f
}

func (f *fixture) run(projectID, path string) *lgtmv1.ActionRun {
	f.t.Helper()
	req := connect.NewRequest(&lgtmv1.RunActionRequest{WorkflowSha256: fixtureDigest, ProjectId: projectID, Path: path})
	req.Header().Set(store.RequestKeyHeader, "key-"+path)
	res, err := f.part.RunAction(f.t.Context(), req)
	if err != nil {
		f.t.Fatalf("RunAction of %s failed: %v", path, err)
	}
	return res.Msg.GetRun()
}

// list keeps the listing of a place, as the Actions tab or the loop's refresh does.
func (f *fixture) list(pl place) {
	f.t.Helper()
	if _, err := f.part.listPlace(f.t.Context(), pl); err != nil {
		f.t.Fatalf("The listing of %s failed: %v", pl.scope(), err)
	}
}

func (f *fixture) runs(pl place) []*lgtmv1.ActionRun {
	f.t.Helper()
	var runs []*lgtmv1.ActionRun
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		runs, err = readRuns(ctx, tx, runFilter{place: pl, limit: keptRuns})
		return err
	}); err != nil {
		f.t.Fatalf("The runs could not be read: %v", err)
	}
	return runs
}

func (f *fixture) one(id string) *lgtmv1.ActionRun {
	f.t.Helper()
	var runs []*lgtmv1.ActionRun
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		runs, err = readRuns(ctx, tx, runFilter{runID: id})
		return err
	}); err != nil || len(runs) != 1 {
		f.t.Fatalf("The run %s could not be read: %v", id, err)
	}
	return runs[0]
}

// report applies a machine's report as Link's write would.
func (f *fixture) report(machineID string, event *linkv1.Event, apply func(context.Context, *store.Tx, string, *linkv1.Event) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return apply(ctx, tx, machineID, event)
	}); err != nil {
		var dbErr *store.Error
		if errors.As(err, &dbErr) {
			f.t.Fatalf("The report could not be applied: %v (%s %s)", err, dbErr.SQLState, dbErr.Constraint)
		}
		f.t.Fatalf("The report could not be applied: %v", err)
	}
}

func (f *fixture) step(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatalf("A pass failed: %v", err)
	}
}

func runActions(sent []sentCommand) []*linkv1.RunAction {
	var out []*linkv1.RunAction
	for _, c := range sent {
		if run := c.command.GetRunAction(); run != nil {
			out = append(out, run)
		}
	}
	return out
}

// An owner's run works on the head of the lead's worktree, carries the project's role of its file,
// and waits as queued while the machine runs another action.
func TestOwnerRunsQueueOnTheirMachineWithTheirRoles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	full := f.run("p1", fullPath)
	if full.GetState() != lgtmv1.RunState_RUN_STATE_QUEUED || full.GetRole() != lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN ||
		full.GetCommit() != headOne || full.GetBranch() != "lgtm/shop" || full.GetRunnerId() != desk || full.GetName() != "Full run" {
		t.Fatalf("The full run is %v.", full)
	}
	check := f.run("p1", checkYml)
	if check.GetRole() != lgtmv1.ActionRole_ACTION_ROLE_CHECK {
		t.Fatalf("The check has the role %v.", check.GetRole())
	}
	if build := f.run("p1", buildYml); build.GetRole() != lgtmv1.ActionRole_ACTION_ROLE_UNSPECIFIED {
		t.Fatalf("Another action has the role %v.", build.GetRole())
	}
	f.step(f.part.dispatch(t.Context()))
	f.step(f.part.dispatch(t.Context()))
	sent := runActions(f.link.sent())
	if len(sent) != 1 || sent[0].GetRunId() != full.GetId() || sent[0].GetCommit() != headOne ||
		sent[0].GetCheckoutPath() != "/work/trees/lead" || sent[0].GetFile() != fullPath {
		t.Fatalf("The machine received %v, want only the first run.", sent)
	}
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: full.GetId(), Outcome: linkv1.RunState_RUN_STATE_PASSED}}}, f.part.runEnded)
	f.step(f.part.dispatch(t.Context()))
	if sent = runActions(f.link.sent()); len(sent) != 2 || sent[1].GetRunId() != check.GetId() {
		t.Fatalf("After the first run ended, the machine received %v, want the check next.", sent)
	}
	if _, err := f.part.RunAction(t.Context(), connect.NewRequest(&lgtmv1.RunActionRequest{WorkflowSha256: fixtureDigest, ProjectId: "p1", Path: fullPath})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A run without a request key gave %v.", err)
	}
	req := connect.NewRequest(&lgtmv1.RunActionRequest{WorkflowSha256: fixtureDigest, ProjectId: "p1", Path: ".github/workflows/missing.yml"})
	req.Header().Set(store.RequestKeyHeader, "missing")
	if _, err := f.part.RunAction(t.Context(), req); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("A missing file gave %v.", err)
	}
}

// The machine's reports show the plan, each step's progress and the end with its tests; a run that
// the machine never took is errored; a log is read in parts and reads as gone when the machine no
// longer keeps it.
func TestReportsShowProgressAndTheEnd(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	run := f.run("p1", checkYml)
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{
		RunId: run.GetId(), Jobs: []*linkv1.ActionJobPlan{{Id: "test", Name: "Test", Steps: []string{"Check out", "Run tests"}}},
	}}}, f.part.runStarted)
	// A report of another machine changes nothing.
	f.report(laptop, &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
		RunId: run.GetId(), Job: 0, Step: 0, State: linkv1.RunState_RUN_STATE_FAILED}}}, f.part.stepChanged)
	exit := int32(0)
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
		RunId: run.GetId(), Job: 0, Step: 0, State: linkv1.RunState_RUN_STATE_PASSED, ExitCode: &exit}}}, f.part.stepChanged)
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
		RunId: run.GetId(), Job: 0, Step: 1, State: linkv1.RunState_RUN_STATE_RUNNING}}}, f.part.stepChanged)
	got := f.one(run.GetId())
	job := got.GetJobs()[0]
	if got.GetState() != lgtmv1.RunState_RUN_STATE_RUNNING || got.StartedAt == nil || job.GetState() != lgtmv1.RunState_RUN_STATE_RUNNING ||
		job.GetSteps()[0].GetState() != lgtmv1.RunState_RUN_STATE_PASSED || job.GetSteps()[0].GetExitCode() != 0 ||
		job.GetSteps()[0].EndedAt == nil || job.GetSteps()[1].GetState() != lgtmv1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("The running run is %v.", got)
	}
	log, err := f.part.ReadActionLog(t.Context(), connect.NewRequest(&lgtmv1.ReadActionLogRequest{RunId: run.GetId(), Step: 1, Offset: 3}))
	if err != nil || string(log.Msg.GetData()) != "1 passed" || log.Msg.GetSize() != 11 || log.Msg.GetGone() {
		t.Fatalf("The log read %v, %v.", log, err)
	}
	gone, err := f.part.ReadActionLog(t.Context(), connect.NewRequest(&lgtmv1.ReadActionLogRequest{RunId: run.GetId(), Step: 9}))
	if err != nil || !gone.Msg.GetGone() {
		t.Fatalf("A log the machine no longer keeps read %v, %v.", gone, err)
	}
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: run.GetId(), Outcome: linkv1.RunState_RUN_STATE_FAILED, Reason: "A step failed.",
		Tests: &linkv1.TestCounts{Passed: 12, Failed: 1, Failures: []*linkv1.TestFailure{{Name: "TestCart", File: "cart_test.go", Message: "want 2"}}},
	}}}, f.part.runEnded)
	got = f.one(run.GetId())
	job = got.GetJobs()[0]
	if got.GetState() != lgtmv1.RunState_RUN_STATE_FAILED || got.EndedAt == nil || got.GetReason() != "A step failed." ||
		got.GetTests().GetPassed() != 12 || got.GetTests().GetFailures()[0].GetName() != "TestCart" ||
		job.GetSteps()[1].GetState() != lgtmv1.RunState_RUN_STATE_FAILED || job.GetState() != lgtmv1.RunState_RUN_STATE_FAILED {
		t.Fatalf("The ended run is %v.", got)
	}

	never := f.run("p1", fullPath)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.part.settleRun(ctx, tx, link.Settlement{MachineID: desk, Outcome: link.OutcomeExpired,
			Command: &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: &linkv1.RunAction{RunId: never.GetId()}}}})
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.one(never.GetId()); got.GetState() != lgtmv1.RunState_RUN_STATE_ERRORED || got.GetReason() != sentenceNotTaken {
		t.Fatalf("A run the machine never took is %v.", got)
	}
}

// Cancel ends a queued run at once, and sends CancelActionRun for a run that its machine holds.
func TestCancelStopsQueuedAndSentRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.run("p1", checkYml)
	second := f.run("p1", fullPath)
	f.step(f.part.dispatch(t.Context()))
	cancel := func(id string) {
		req := connect.NewRequest(&lgtmv1.CancelActionRunRequest{RunId: id})
		req.Header().Set(store.RequestKeyHeader, "cancel-"+id)
		if _, err := f.part.CancelActionRun(t.Context(), req); err != nil {
			t.Fatalf("CancelActionRun failed: %v", err)
		}
	}
	cancel(second.GetId())
	if got := f.one(second.GetId()); got.GetState() != lgtmv1.RunState_RUN_STATE_CANCELLED || got.GetReason() != sentenceCancelled {
		t.Fatalf("The queued run is %v after its cancellation.", got)
	}
	cancel(first.GetId())
	var cancels []string
	for _, c := range f.link.sent() {
		if c.command.GetCancelActionRun() != nil {
			cancels = append(cancels, c.command.GetCancelActionRun().GetRunId())
		}
	}
	if len(cancels) != 1 || cancels[0] != first.GetId() || f.one(first.GetId()).GetState() != lgtmv1.RunState_RUN_STATE_QUEUED {
		t.Fatalf("The sent run's cancellation sent %v.", cancels)
	}
}

// A run that an agent started names the agent, and the agent hears the run's end as a notice.
func TestAnAgentHearsTheEndOfItsRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.list(place{projectID: "p1"})
	var run *lgtmv1.ActionRun
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		run, err = f.part.StartForAgent(ctx, tx, worker, &linkv1.RunActionRequest{Path: checkYml, Commit: headTwo})
		return err
	}); err != nil {
		t.Fatalf("The agent's run did not start: %v", err)
	}
	if run.GetBranch() != "lgtm/shop-w1" || run.GetCommit() != headTwo || run.GetProjectId() != "p1" {
		t.Fatalf("The agent's run is %v.", run)
	}
	f.step(f.part.dispatch(t.Context()))
	if sent := runActions(f.link.sent()); len(sent) != 1 || sent[0].GetCheckoutPath() != "/work/trees/w1" {
		t.Fatalf("The machine received %v.", sent)
	}
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: run.GetId(), Outcome: linkv1.RunState_RUN_STATE_PASSED, Tests: &linkv1.TestCounts{Passed: 4}}}}, f.part.runEnded)
	f.step(f.part.deliverNotices(t.Context()))
	f.step(f.part.deliverNotices(t.Context()))
	if len(f.link.notices) != 1 || !strings.HasPrefix(f.link.notices[0], desk+" "+worker+" ") ||
		!strings.Contains(f.link.notices[0], "passed") || !strings.Contains(f.link.notices[0], "4 passed") {
		t.Fatalf("The notices are %q.", f.link.notices)
	}
}

// A merge that waits for the owner starts the project's actions whose pull_request trigger names
// the target, and a merge that was made starts the repository's actions whose push trigger names it.
// Each merge starts its runs once.
func TestMergesStartTheActionsOfTheirTriggers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO project_merges VALUES ('p1', 'waiting', 'main', NULL, $1, NULL)`, f.now.Add(-time.Minute))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.step(f.part.fireMerges(t.Context()))
	f.step(f.part.fireMerges(t.Context()))
	runs := f.runs(place{projectID: "p1"})
	if len(runs) != 1 || runs[0].GetPath() != fullPath || runs[0].GetRole() != lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN ||
		runs[0].GetCommit() != headOne {
		t.Fatalf("The waiting merge started %v, want the full run once.", runs)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE project_merges SET state = 'merged', merge_commit = $1, merged_at = $2`, merged, f.now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.step(f.part.fireMerges(t.Context()))
	f.step(f.part.fireMerges(t.Context()))
	repo := f.runs(place{repositoryID: "r1"})
	if len(repo) != 1 || repo[0].GetPath() != buildYml || repo[0].GetCommit() != merged || repo[0].GetBranch() != "main" ||
		repo[0].GetRunnerId() != laptop || repo[0].GetProjectId() != "" {
		t.Fatalf("The merge started %v, want the build of the repository once.", repo)
	}
}

func TestRepositoryRunUsesTheActiveProjectCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
VALUES ('f2', 'r1', $1, '/work/pinned')`, desk); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO projects (id, repository_id, lead_agent_id, kind, folder_id, machine_id)
VALUES ('repo-project', 'r1', 'repo-lead', 'repository', 'f2', $1)`, desk)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	req := connect.NewRequest(&lgtmv1.RunActionRequest{WorkflowSha256: fixtureDigest, RepositoryId: "r1", Path: buildYml})
	req.Header().Set(store.RequestKeyHeader, "run-repository-action")
	res, err := f.part.RunAction(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	run := res.Msg.GetRun()
	if run.GetRunnerId() != desk || run.GetBranch() != "main" || run.GetProjectId() != "" {
		t.Fatalf("The repository run was %v, want a repository run on main at the desk.", run)
	}
	if len(f.link.listings) != 1 || f.link.listings[0] != "/work/pinned" {
		t.Fatalf("The listings were %v, want the pinned checkout.", f.link.listings)
	}
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		record, err := readRunRecord(ctx, tx, run.GetId(), false)
		if err == nil && record.checkoutPath != "/work/pinned" {
			t.Errorf("The queued checkout was %q, want /work/pinned.", record.checkoutPath)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	pl := place{repositoryID: "r1"}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET machine_id = $1 WHERE id = 'repo-project'`, laptop)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.part.resolve(t.Context(), pl); !errors.Is(err, errNoCheckout) {
		t.Fatalf("The project with an attachment on a different machine returned %v, want no checkout.", err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET archived = true WHERE id = 'repo-project'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	where, err := f.part.resolve(t.Context(), pl)
	if err != nil || where.machineID != laptop || where.checkoutPath != "/work/shop" {
		t.Fatalf("The repository without an active project resolved to %+v, %v, want its first folder.", where, err)
	}
}

func TestPushTriggersRespectInlineAndIndentlessBranchFilters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.link.files = []*linkv1.ActionFile{
		{Path: buildYml, WorkflowSha256: fixtureDigest, TriggerLines: []string{"push: {branches: [main]}"}},
		{Path: checkYml, WorkflowSha256: fixtureDigest, TriggerLines: []string{"push:", "  branches:", "  - main"}},
	}
	pl := place{repositoryID: "r1"}
	f.step(f.part.fireOnce(t.Context(), "push-feature", pl, "push", "feature", headOne))
	if runs := f.runs(pl); len(runs) != 0 {
		t.Fatalf("The push to feature started %v, want no runs.", runs)
	}
	f.step(f.part.fireOnce(t.Context(), "push-main", pl, "push", "main", headTwo))
	if runs := f.runs(pl); len(runs) != 2 || runs[0].GetBranch() != "main" || runs[1].GetBranch() != "main" {
		t.Fatalf("The push to main started %v, want both workflows on main.", runs)
	}
}

// The nightly full run starts once a night after its hour, and not when the branch's head is the
// commit of the newest full run. A schedule starts its file at its minute.
func TestTheNightlyFullRunAndSchedules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.now = time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	f.step(f.part.fireNightly(t.Context()))
	if runs := f.runs(place{projectID: "p1"}); len(runs) != 0 {
		t.Fatalf("Before the hour, the night started %v.", runs)
	}
	f.now = time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)
	f.step(f.part.fireNightly(t.Context()))
	f.step(f.part.fireNightly(t.Context()))
	runs := f.runs(place{projectID: "p1"})
	if len(runs) != 1 || runs[0].GetPath() != fullPath || runs[0].GetRole() != lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN {
		t.Fatalf("The night started %v, want one full run.", runs)
	}
	// The schedule of nightly.yml matches 02:00 too.
	f.step(f.part.fireSchedules(t.Context()))
	f.step(f.part.fireSchedules(t.Context()))
	if runs = f.runs(place{projectID: "p1"}); len(runs) != 2 || runs[0].GetPath() != nightYml {
		t.Fatalf("The schedule started %v.", runs)
	}
	f.now = f.now.Add(24 * time.Hour)
	f.step(f.part.fireNightly(t.Context()))
	if runs = f.runs(place{projectID: "p1"}); len(runs) != 2 {
		t.Fatalf("An unchanged branch started another night: %v.", runs)
	}
	f.link.head = headTwo
	f.now = f.now.Add(24 * time.Hour)
	f.step(f.part.fireNightly(t.Context()))
	if runs = f.runs(place{projectID: "p1"}); len(runs) != 3 || runs[0].GetCommit() != headTwo {
		t.Fatalf("A changed branch started %v.", runs)
	}
	// The lead hears the end of a nightly run in one line.
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: runs[0].GetId(), Outcome: linkv1.RunState_RUN_STATE_PASSED}}}, f.part.runEnded)
	f.step(f.part.deliverNotices(t.Context()))
	if len(f.link.notices) != 1 || !strings.HasPrefix(f.link.notices[0], desk+" "+lead+" ") || strings.Contains(f.link.notices[0], "\n") {
		t.Fatalf("The lead's notices are %q.", f.link.notices)
	}
}

// The evidence of a merge holds the full run on the head, the newest product review, and the size
// of the change against the merge target.
func TestMergeEvidence(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	older := f.run("p1", fullPath)
	f.link.head = headTwo
	req := connect.NewRequest(&lgtmv1.RunActionRequest{WorkflowSha256: fixtureDigest, ProjectId: "p1", Path: fullPath})
	req.Header().Set(store.RequestKeyHeader, "second")
	onHead, err := f.part.RunAction(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO review_series VALUES ('s1', 'p1', 'sprint-1', 2, now() - interval '1 hour'), ('s0', 'p1', 'sprint-1', 1, now());
INSERT INTO tasks VALUES ('t1', 's1', 1, 1, 2, 6), ('t2', 's1', 2, 2, 1, 9), ('t3', 's0', 1, 1, 1, 3)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := f.part.GetMergeEvidence(t.Context(), connect.NewRequest(&lgtmv1.GetMergeEvidenceRequest{ProjectId: "p1"}))
	if err != nil {
		t.Fatal(err)
	}
	e := res.Msg
	if e.GetBranch() != "lgtm/shop" || e.GetHead() != headTwo || e.GetTarget() != "main" ||
		e.GetFullRun().GetId() != onHead.Msg.GetRun().GetId() || !e.GetFullRunOnHead() ||
		e.GetReview().GetRound() != 2 || e.GetReview().GetVerdict() != "pass" || e.GetReview().GetGrade() != 9 ||
		e.GetFiles() != 3 || e.GetAdded() != 40 || e.GetDeleted() != 7 {
		t.Fatalf("The evidence is %v.", e)
	}
	f.link.head = "4444444444444444444444444444444444444444"
	res, err = f.part.GetMergeEvidence(t.Context(), connect.NewRequest(&lgtmv1.GetMergeEvidenceRequest{ProjectId: "p1"}))
	if err != nil || res.Msg.GetFullRunOnHead() || res.Msg.GetFullRun().GetId() == older.GetId() {
		t.Fatalf("Without a run on the head, the evidence is %v, %v; want the newest full run of the branch.", res, err)
	}
}
