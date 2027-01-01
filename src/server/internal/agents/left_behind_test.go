package agents

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// startFor starts an agent for a lead and lets its machine report the start.
func (f *stoppedStartFixture) startFor(t *testing.T, request WorkerStart) reportLead {
	t.Helper()
	var worker StartedWorker
	f.write(t, func(ctx context.Context, tx *store.Tx) (err error) {
		worker, err = f.service.StartWorker(ctx, tx, f.machine, request)
		if err == nil {
			_, err = tx.Exec(ctx, "UPDATE model_policy_attempts SET state='uncertain' WHERE resolution_id=$1", worker.Resolution.Id)
		}
		return err
	})
	report := f.report(t, worker)
	started := report.started(report.run)
	started.ModelId, started.EffortId = proto.String(worker.ModelID), proto.String(worker.EffortID)
	started.WorktreePath = proto.String("worktrees/" + worker.ID)
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.machine, started)
	})
	return report
}

func (f *stoppedStartFixture) teamLead(t *testing.T, b *board.Board) reportLead {
	t.Helper()
	lead := f.startFor(t, WorkerStart{LeadID: f.lead, Role: v1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask, AssignmentSprintID: "sprint"})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return b.StartTeam(ctx, tx, f.lead, lead.agent, "sprint", "Parser")
	})
	return lead
}

func (f *stoppedStartFixture) closeWorker(t *testing.T, lead, worker string) (err error) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err = f.service.CloseWorker(ctx, tx, f.machine, lead, worker)
		if refusal := new(WorkerRefusal); errors.As(err, &refusal) {
			return nil
		}
		return err
	})
	return err
}

func (f *stoppedStartFixture) stopAsked(t *testing.T, agent string) (asked bool) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agent_stop_intents WHERE agent_id=$1)", agent).Scan(&asked)
	})
	return asked
}

// A team lead that takes over a sprint stops the workers that the ended lead left, and the task of
// such a worker becomes free. The workers of a lead that runs, or that starts again by itself, stay.
func TestLeadStopsTheWorkersThatAnEarlierLeadLeft(t *testing.T) {
	t.Parallel()
	const stopped = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		b := board.New(f.db, f.service.registry, nil)
		f.service.WorkerBoard = b
		f.exec(t, "INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256) SELECT 'other',project_id,repository_id,2,'Printer',goal,priority,phase_id,lane,2,depends_on,plan,workflow_sha256 FROM sprints WHERE id='sprint'")
		earlier := f.teamLead(t, b)
		worker := f.startFor(t, WorkerStart{LeadID: earlier.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, TaskID: "build"})
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", worker.agent)

		// The project's lead has no claim on the worker of a lead that runs.
		requireKept := func(lead, why string) {
			t.Helper()
			if err := f.closeWorker(t, lead, worker.agent); !errors.Is(err, errWorkerUnknown) || f.stopAsked(t, worker.agent) {
				t.Fatalf("The stop of a worker %s returned %v.", why, err)
			}
		}
		requireKept(f.lead, "of an active lead")
		f.end(t, earlier, stopped)
		later := f.teamLead(t, b)
		f.exec(t, "UPDATE agents SET resume_mark='without_turn' WHERE id=$1", earlier.agent)
		requireKept(later.agent, "of a lead that starts again")
		requireKept(f.lead, "of a lead that starts again")
		f.exec(t, "UPDATE agents SET resume_mark=NULL WHERE id=$1", earlier.agent)
		f.exec(t, "UPDATE agents SET assignment_sprint_id='other' WHERE id=$1", earlier.agent)
		requireKept(later.agent, "of another team")
		f.exec(t, "UPDATE agents SET assignment_sprint_id='sprint' WHERE id=$1", earlier.agent)

		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := WorkerOf(ctx, tx, later.agent, worker.agent); !errors.Is(err, errWorkerUnknown) {
				t.Errorf("The later lead may also read the worker: %v", err)
			}
			return nil
		})
		if err := f.closeWorker(t, later.agent, worker.agent); err != nil || !f.stopAsked(t, worker.agent) {
			t.Fatalf("The later lead did not stop the worker that the earlier lead left: %v", err)
		}
		f.end(t, worker, stopped)
		next := f.startFor(t, WorkerStart{LeadID: later.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, TaskID: "build"})
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := b.AssignTask(ctx, tx, later.agent, &linkv1.AssignTaskRequest{TaskId: "build", WorkerId: next.agent})
			return err
		})

		f.service.Closings = &settings.Closings{}
		// Another team lead has ended, so the project's lead stops its worker.
		f.end(t, later, stopped)
		if err := f.closeWorker(t, f.lead, next.agent); err != nil || !f.stopAsked(t, next.agent) {
			t.Fatalf("The project's lead did not stop the worker of an ended team lead: %v", err)
		}
		// The notice of its end goes to the ended lead, so the lead that stopped it gets one too.
		f.end(t, next, stopped)
		f.hearsOnce(t, next.agent)
	})
}

// hearsOnce requires that the project's lead heard once that the agent has ended.
func (f *stoppedStartFixture) hearsOnce(t *testing.T, agent string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var heard int
		err := tx.QueryRow(ctx, `WITH heard AS (SELECT name || ' has ended. Its place is free.' AS text FROM agents WHERE id=$2)
SELECT (SELECT count(*) FROM agent_waiting_notices n JOIN heard h ON h.text=n.text WHERE n.lead_id=$1)
    + (SELECT count(*) FROM thread_items i JOIN heard h ON h.text=i.text WHERE i.agent_id=$1)`, f.lead, agent).Scan(&heard)
		if err == nil && heard != 1 {
			t.Errorf("The project's lead heard %d times that the agent ended, want once.", heard)
		}
		return err
	})
}

// The owner's answer to a lead stops a worker of another lead. The asking lead hears when it ended,
// and not before.
func TestLeadHearsTheEndOfTheAgentThatItsQuestionStopped(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		b := board.New(f.db, f.service.registry, nil)
		f.service.WorkerBoard, f.service.Closings = b, &settings.Closings{}
		team := f.teamLead(t, b)
		worker := f.startFor(t, WorkerStart{LeadID: team.agent, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, TaskID: "build"})
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			name, err := f.service.StopChoice(ctx, tx, f.lead, worker.agent)
			if err != nil {
				return err
			}
			told, err := f.service.StopChosen(ctx, tx, f.lead, worker.agent, name)
			if !strings.Contains(told, name) || !strings.Contains(told, "not ended yet") {
				t.Errorf("The lead read %q about the stop of %q.", told, name)
			}
			return err
		})
		f.end(t, worker, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.hearsOnce(t, worker.agent)
	})
}
