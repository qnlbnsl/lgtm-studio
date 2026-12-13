package actions

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestReadActionRunScopeAndLogBudget(t *testing.T) {
	f := newFixture(t)
	var ids []string
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN kind text NOT NULL DEFAULT 'work';
INSERT INTO projects (id, repository_id, lead_agent_id, kind) VALUES ('repo-project', 'r1', 'repo-lead', 'repository');
INSERT INTO agents (id, project_id, machine_id) VALUES ('repo-lead', 'repo-project', '`+desk+`');`); err != nil {
			return err
		}
		for _, scope := range []place{{repositoryID: "r1"}, {projectID: "p1"}, {projectID: "other-work"}, {projectID: "repo-project"}} {
			if err := keepListing(ctx, tx, scope, []*linkv1.ActionFile{{Path: checkYml, WorkflowSha256: fixtureDigest}}, f.now); err != nil {
				return err
			}
			id, err := createRun(ctx, tx, newRun{
				where: target{place: scope, repositoryID: "r1", machineID: desk, checkoutPath: "/work/held"},
				path:  checkYml, commit: headOne, starter: starterOwner,
			})
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		event := &linkv1.Event{Report: &linkv1.Event_ActionRunStarted{
			ActionRunStarted: &linkv1.ActionRunStarted{RunId: ids[0], Jobs: []*linkv1.ActionJobPlan{
				{Id: "prep", Steps: []string{"Prepare"}},
				{Id: "test", Name: "Test", Steps: []string{"Run tests"}},
			}},
		}}
		if err := f.part.runStarted(ctx, tx, desk, event); err != nil {
			return err
		}
		return f.part.stepChanged(ctx, tx, desk, &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{
			ActionStepChanged: &linkv1.ActionStepChanged{RunId: ids[0], Job: 1, State: linkv1.RunState_RUN_STATE_RUNNING},
		}})
	}); err != nil {
		t.Fatal(err)
	}

	machine := &toolLogMachine{fakeLink: f.link}
	f.part.SetMachines(machine)
	read := func(agent string, request *linkv1.ReadActionRunRequest) *linkv1.CallToolResponse {
		t.Helper()
		var result *linkv1.CallToolResponse
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			result, err = f.part.ReadActionRunTool(ctx, tx, agent, request)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return result
	}
	request := &linkv1.ReadActionRunRequest{RunId: ids[0], Job: proto.Uint32(1), Step: proto.Uint32(0), Offset: proto.Uint64(4)}
	progress := read("repo-lead", request).GetReadActionRun()
	if progress.GetState() != linkv1.RunState_RUN_STATE_RUNNING || progress.GetJob() != 1 || len(progress.GetJobs()) != 2 ||
		progress.GetJobs()[0].GetName() != "prep" || progress.GetJobs()[1].GetState() != linkv1.RunState_RUN_STATE_RUNNING ||
		len(progress.GetSteps()) != 1 || progress.GetSteps()[0].GetName() != "Run tests" ||
		progress.GetSteps()[0].GetState() != linkv1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("The progress was %v.", progress)
	}
	log := progress.GetLog()
	if len(log.GetText()) != toolLogPiece || log.GetNextOffset() != toolLogPiece+4 || log.GetSize() != 2*toolLogPiece ||
		log.GetGone() || log.GetError() != "" || machine.machine != desk || machine.request.Download != toolLogPiece ||
		machine.request.Call.GetReadActionLog().GetLength() != toolLogPiece ||
		machine.request.Call.GetReadActionLog().GetOffset() != 4 {
		t.Fatalf("The log had %d bytes and next offset %d. The request was %v.", len(log.GetText()), log.GetNextOffset(), machine.request)
	}

	for _, test := range []struct{ agent, run string }{{worker, ids[0]}, {worker, ids[2]}, {"repo-lead", ids[1]}, {"repo-lead", "missing"}} {
		refusal := read(test.agent, &linkv1.ReadActionRunRequest{RunId: test.run, Job: proto.Uint32(0), Step: proto.Uint32(0)}).GetRefusal()
		if refusal.GetSentence() != errNoRun.Error() {
			t.Errorf("The out-of-scope or missing run returned %v.", refusal)
		}
	}
	if repoProjectRun := read("repo-lead", &linkv1.ReadActionRunRequest{RunId: ids[3]}).GetReadActionRun(); repoProjectRun.GetRunId() != ids[3] {
		t.Fatalf("A run in the repository agent's own project returned %v.", repoProjectRun)
	}
	queued := read(worker, &linkv1.ReadActionRunRequest{RunId: ids[1]}).GetReadActionRun()
	if queued.GetState() != linkv1.RunState_RUN_STATE_QUEUED || queued.Job != nil || queued.GetLog() != nil || machine.calls != 1 {
		t.Fatalf("The run without a plan was %v, after %d log calls.", queued, machine.calls)
	}
}

type toolLogMachine struct {
	*fakeLink
	machine string
	request machinecalls.Request
	calls   int
}

func (m *toolLogMachine) Call(_ context.Context, machine string, request machinecalls.Request) (machinecalls.Result, error) {
	m.machine, m.request = machine, request
	m.calls++
	return machinecalls.Result{
		Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadActionLog{ReadActionLog: &linkv1.FileInfo{Size: 2 * toolLogPiece}}},
		Data:  []byte(strings.Repeat("x", 2*toolLogPiece)),
	}, nil
}
