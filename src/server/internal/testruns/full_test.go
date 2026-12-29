package testruns

import (
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func newFullFixture(t *testing.T, definition string) *fixture {
	t.Helper()
	if _, err := ParseDefinition(definition); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "testruns_full")
	sum := sha256.Sum256([]byte(definition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_definitions (repository_id, definition, sha256, approved_at)
VALUES ($1, $2, $3, clock_timestamp() - interval '2 hours')`, f.repository, definition, sum[:]); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT folder_id, repository_id, machine_id, '/checkout' FROM projects WHERE id = $1`, f.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind)
SELECT $2, repository_id, folder_id, machine_id, $3, 'repository', 'goal', 'repository'
FROM projects WHERE id = $1`, f.project, newID(t), newID(t))
		return err
	})
	return f
}

func (f *fixture) scheduled(t *testing.T, branch string) string {
	t.Helper()
	for range 2 {
		if err := f.part.scheduleFullRuns(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	packed := f.commands.take(f.agentMachine)
	if branch == "" && len(packed) == 0 {
		return ""
	}
	if len(packed) != 1 || packed[0].GetPackTestSource().GetBranch() != branch {
		t.Fatalf("expected one request for %q, got %v", branch, packed)
	}
	if branch == "work" && packed[0].GetPackTestSource().GetMergeTarget() != "main" {
		t.Fatal("project run did not request the merge base")
	}
	return packed[0].GetPackTestSource().GetRunId()
}

func TestFullRunSchedule(t *testing.T) {
	t.Parallel()
	f := newFullFixture(t, `{"full_run":"scheduled","interval_hours":1,"suites":[{"key":"unit","kind":"go"}]}`)
	settings := getPresetSettings(t, f)
	if settings.FullRun != "scheduled" || settings.IntervalHours != 1 {
		t.Fatal(settings)
	}
	f.commands.offline[f.agentMachine] = true
	f.scheduled(t, "")
	delete(f.commands.offline, f.agentMachine)
	runID := f.scheduled(t, "main")
	if _, err := f.part.StopTestRun(t.Context(), request(f, &lgtmv1.StopTestRunRequest{RunId: runID})); err != nil {
		t.Fatal(err)
	}
	f.scheduled(t, "")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE test_runs SET created_at = created_at - interval '2 hours' WHERE id = $1", runID)
		return err
	})
	if runID == f.scheduled(t, "main") {
		t.Fatal("reused an expired schedule")
	}
}

func TestFullRunGatesProjectMerge(t *testing.T) {
	t.Parallel()
	f := newFullFixture(t, `{"full_run":"before_merge","suites":[{"key":"unit","kind":"go"}]}`)
	runner := f.addMachine(t, "runner", "Linux", "amd64", true)
	service := projects.NewService(f.store, nil, f.part.registry, f.commands, nil, t.Context())
	service.SetMergeTests(f.part)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_base_merges (repository_id, branch, project_id, merge_commit, merged_at)
VALUES ($1,'main',$2,'previous',clock_timestamp())`, f.repository, f.project); err != nil {
			return err
		}
		_, err := service.RequestMerge(ctx, tx, f.repository, f.project, "")
		return err
	})
	approve := func() error {
		_, err := service.ApproveMerge(t.Context(), request(f, &lgtmv1.ApproveMergeRequest{ProjectId: f.project}))
		return err
	}
	if err := approve(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a missing full run should hold the merge, got %v", err)
	}
	runID := f.scheduled(t, "work")
	if _, err := f.part.StartTestRun(t.Context(), request(f, &lgtmv1.StartTestRunRequest{
		RepositoryId: f.repository, ProjectId: &f.project,
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a duplicate packing was accepted: %v", err)
	}
	source := &linkv1.TestSource{TreeId: strings.Repeat("a", 40), Commit: proto.String(strings.Repeat("b", 40))}
	data := []byte("source")
	header := f.header(source.TreeId, data)
	header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}
	if _, err := f.upload(t, header, data); err != nil {
		t.Fatal(err)
	}
	f.report(t, f.agentMachine, f.part.testSourcePacked, &linkv1.Event{Report: &linkv1.Event_TestSourcePacked{
		TestSourcePacked: &linkv1.TestSourcePacked{RunId: runID, Result: &linkv1.TestSourcePacked_Source{Source: source}},
	}})
	next := func() *linkv1.Command {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		commands := f.commands.take(runner)
		if len(commands) != 1 {
			t.Fatalf("wanted one runner job, got %v", commands)
		}
		return commands[0]
	}
	list := next().GetListTests()
	f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: list.JobId, Pages: 1, ItemCount: 1, Items: []string{"pkg TestA"},
	}}})
	job := next().GetRunTestPart()
	f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: job.JobId, Results: []*linkv1.TestItemResult{{Item: "pkg TestA", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED}},
	}}})
	f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: job.JobId, ResultCount: 1,
	}}})
	// A new published head or definition cannot borrow a passing result.
	change := func(query string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, query)
			return err
		})
	}
	change("UPDATE project_merges SET published_head=repeat('d',40)")
	if err := approve(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("the gate accepted a stale published head: %v", err)
	}
	change("UPDATE project_merges SET published_head=''")
	change("UPDATE test_definitions SET sha256=decode(repeat('00',32),'hex')")
	if err := approve(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("the gate accepted a stale definition: %v", err)
	}
	change("UPDATE test_definitions SET sha256=(SELECT definition_sha256 FROM test_runs LIMIT 1)")
	if err := approve(); err != nil {
		t.Fatalf("passing run %v failed approval: %v", f.run(t, runID), err)
	}
	sent := f.commands.take(f.agentMachine)
	if len(sent) != 1 || sent[0].GetMergeBranch().GetExpectedHead() != source.GetCommit() ||
		sent[0].GetMergeBranch().GetBranch() != "" || sent[0].GetMergeBranch().GetTestedBranch() != "work" {
		t.Fatalf("merge did not pin the tested commit: %v", sent)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var commandID string
		if err := tx.QueryRow(ctx, "SELECT command_id FROM project_merges WHERE project_id=$1", f.project).Scan(&commandID); err != nil {
			return err
		}
		return service.ApplyBranchMerged(ctx, tx, f.agentMachine, &linkv1.BranchMerged{
			CommandId: commandID, OperationId: sent[0].GetMergeBranch().OperationId,
			Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{
				MergeCommit: strings.Repeat("c", 40), BranchHead: source.GetCommit(), ChangedPathsKnown: true, ChangedPaths: []string{"a.go"},
			}},
		})
	})
	if got := getPresetSettings(t, f).MergesSincePass; got != 1 {
		t.Fatalf("the passing project run should cover older merges after landing, got %d", got)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := service.RequestMerge(ctx, tx, f.repository, f.project, "")
		return err
	})
	if err := approve(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a later merge reused the older result: %v", err)
	}
	if nextRun := f.scheduled(t, "work"); nextRun == runID {
		t.Fatal("a later merge did not get a new run")
	}
}

func TestFullRunIndexGapsAndMergeCount(t *testing.T) {
	t.Parallel()
	const definition = `{"suites":[{"key":"unit","kind":"go","index":[{"paths":["a.go"],"items":["pkg TestA"]}]}]}`
	f := newFullFixture(t, definition)
	f.scheduled(t, "")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_runs (id, repository_id, project_id, class, scope, tree_id, with_changes, source_bytes,
    source_sha256, definition, definition_sha256, definition_differs, state, changed_paths_known, changed_paths, selection)
SELECT 'scoped', repository_id, $2, 'check', 1, 'tree', false, 1, '', definition, sha256, false, 'running', true,
    ARRAY['a.go'], '{"Suites":{"unit":["pkg TestA"]}}' FROM test_definitions WHERE repository_id = $1`, f.repository, f.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO test_legs (run_id, suite_key, os, position, state, test_budget_ms)
VALUES ('scoped','unit','linux',1,'running',20000)`); err != nil {
			return err
		}
		for _, commit := range []string{"one", "two", "two"} {
			if _, err := tx.Exec(ctx, `
INSERT INTO project_merges (project_id, state, target, requested_at, merge_commit, merged_at)
VALUES ($1,'merged','main',clock_timestamp(),$2,clock_timestamp())
ON CONFLICT (project_id) DO UPDATE SET merge_commit = $2, merged_at = clock_timestamp()`, f.project, commit); err != nil {
				return err
			}
			if err := f.part.RecordBaseMerge(ctx, tx, f.project, &linkv1.MergeDone{ChangedPathsKnown: true, ChangedPaths: []string{"a.go"}}); err != nil {
				return err
			}
		}
		return nil
	})
	finish := func(outcome string, items ...string) string {
		t.Helper()
		start, err := f.part.StartTestRun(t.Context(), request(f, &lgtmv1.StartTestRunRequest{RepositoryId: f.repository}))
		if err != nil {
			t.Fatal(err)
		}
		id := start.Msg.Run.Id
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE test_runs SET packing_machine_id=NULL, tree_id='tree', commit='commit' WHERE id=$1", id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO test_legs (run_id,suite_key,os,position,state,test_budget_ms,items)
VALUES ($1,'unit','linux',1,$2,20000,$3)`, id, outcome, len(items)); err != nil {
				return err
			}
			for _, name := range items {
				code := 1
				if outcome == legFailed {
					code = 2
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO test_results (run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
VALUES ($1,'unit','linux',$2,'part','runner',$3,1,20000)`, id, name, code); err != nil {
					return err
				}
			}
			return f.part.finishRunIfDone(ctx, tx, id)
		})
		return id
	}
	id := finish(legFailed, "pkg TestA", "pkg TestB")
	run, err := f.part.GetTestRun(t.Context(), connect.NewRequest(&lgtmv1.GetTestRunRequest{RunId: id}))
	if err != nil {
		t.Fatal(err)
	}
	gaps := run.Msg.GetGaps()
	if !slices.Equal(gaps.GetMerges(), []string{"one", "two"}) || !slices.Equal(gaps.Paths, []string{"a.go"}) ||
		len(gaps.Items) != 1 || gaps.Items[0].Item != "pkg TestB" {
		t.Fatalf("unexpected gaps: %v", gaps)
	}
	checkBell := func(want bool) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var got bool
			if err := tx.QueryRow(ctx, "SELECT bell FROM test_runs WHERE id=$1", id).Scan(&got); err != nil {
				return err
			}
			if got != want {
				t.Fatalf("Failure notification = %t, want %t", got, want)
			}
			return nil
		})
	}
	finish(legPassed, "pkg TestB")
	checkBell(true)
	finish(legPassed)
	settings := getPresetSettings(t, f)
	if settings.FullRun != "request" || settings.MergesSincePass != 2 || settings.GetDefinition() != definition || len(settings.Proposals) != 1 {
		t.Fatalf("the owner should still have two merges and one proposed change: %v", settings)
	}
	d, err := ParseDefinition(settings.Proposals[0].Definition)
	if err != nil || len(d.Suites[0].Index) != 2 || d.Suites[0].Index[1].Items[0] != "pkg TestB" {
		t.Fatalf("invalid proposal: %v, %v", d, err)
	}
	finish(legPassed, "pkg TestA", "pkg TestB")
	checkBell(false)
	if got := getPresetSettings(t, f).MergesSincePass; got != 0 {
		t.Fatalf("got %d merges after a complete pass", got)
	}
}
