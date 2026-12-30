package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestRunnerUpdateUsesHeldAssignment(t *testing.T) {
	for _, state := range []string{"blocked", "claimed", "done", "review", "released", "transferred"} {
		t.Run(state, func(t *testing.T) {
			eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
				testTaskResume(t, f, state)
			})
		})
	}
}

func TestRestartRejectsSelectionOfAnotherStart(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		w := f.builder(t)
		f.started(t, w)
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", w.ID)
		f.exec(t, "UPDATE agents SET start_id=$2 WHERE id=$1", w.ID, recordsID(t))
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			saved, err := f.service.modelPolicy.Selection(ctx, tx, w.ID, w.StartID)
			if err != nil {
				return err
			}
			if _, err = f.service.resumeRequest(ctx, tx, f.machine, w.ID, modeACP, saved, false); err != modelpolicy.ErrAssignment {
				t.Fatalf("A different start borrowed the original task: %v", err)
			}
			return nil
		})
	})
}

func testTaskResume(t *testing.T, f *stoppedStartFixture, state string) {
	s := f.service
	p := s.modelPolicy
	work := board.New(f.db, s.registry, nil)
	work.SetModelPolicy(p)
	work.SetWake(s.WakeAgent)
	s.WorkerBoard = work
	f.exec(t, "UPDATE projects SET kind='import',branch='topic',merge_target='main',import_request_id='import' WHERE id=$1", f.project)
	f.exec(t, `INSERT INTO project_stages(project_id,repository_id,phase_id,end_result_agreed,workflow_sha256)
SELECT project_id,repository_id,'import',true,workflow_sha256 FROM sprints WHERE id='sprint'`)
	var w StartedWorker
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		w, err = s.StartWorker(ctx, tx, f.machine, WorkerStart{LeadID: f.lead, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, TaskID: "build", StartPoint: "submitted"})
		if err != nil {
			return err
		}
		return p.DispatchAttempt(ctx, tx, w.Resolution.Id)
	})
	report := f.started(t, w)
	f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", w.ID)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return p.CompleteAssignment(ctx, tx, w.ID, "build")
	})
	f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL,completed_by_agent_id=$1 WHERE id='build'", w.ID)
	resume := state == "blocked" || state == "claimed"
	if state != "done" {
		f.exec(t, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,work_area,complexity_reason,state,added_by_owner,files_changed)
SELECT 'next',project_id,sprint_id,3,'Printer','Repair the printer.',kind,files,depends_on,done_when,complexity,work_area,complexity_reason,'queued',false,files_changed FROM tasks WHERE id='build'`)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := p.Assign(ctx, tx, w.ID, "next"); err != nil {
				return err
			}
			launch, err := p.Selection(ctx, tx, w.ID, w.StartID)
			if err != nil {
				return err
			}
			if launch.GetRequested().GetId() != w.Resolution.Id {
				t.Fatal("Assigning the second task replaced the original launch selection.")
			}
			return nil
		})
		switch state {
		case "released":
			// A handoff leaves the task queued without a holder.
		case "transferred":
			f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='next'", f.lead)
		default:
			f.exec(t, "UPDATE tasks SET state=$1,holder_agent_id=$2 WHERE id='next'", state, w.ID)
		}
	}
	const checkout = "/work/printer"
	f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL,worktree_path=$2 WHERE id=$1", w.ID, checkout)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return s.ApplyAgentEnded(ctx, tx, f.machine, report.ended(report.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED))
	})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var status, reason, start string
		if err := tx.QueryRow(ctx, "SELECT state,coalesce(failure_reason,''),start_id FROM agents WHERE id=$1", w.ID).Scan(&status, &reason, &start); err != nil {
			return err
		}
		if !resume {
			if status != "stopped" || reason != "" || start != w.StartID {
				t.Fatalf("Builder without work became %s (%s) with start %s", status, reason, start)
			}
			var added bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM model_policy_assignments WHERE agent_id=$1 AND start_id<>$2)", w.ID, w.StartID).Scan(&added); err != nil {
				return err
			}
			if added {
				t.Fatal("The restart bound another author assignment.")
			}
			return nil
		}
		if status != "starting" || start == w.StartID {
			t.Fatalf("Builder holding %s task became %s (%s)", state, status, reason)
		}
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT payload FROM link_commands WHERE machine_id=$1 AND id=$2 AND action='start_agent'", f.machine, start).Scan(&data); err != nil {
			return err
		}
		cmd := &linkv1.Command{}
		if err := proto.Unmarshal(data, cmd); err != nil {
			return err
		}
		cmd.Id = start
		if a := cmd.GetStartAgent(); a.GetResumeSessionId() != "scripted-session" || a.GetOpeningTurn() != 0 || a.GetResolvedPath() != checkout || a.GetWorktreeStartPoint() != "submitted" || !a.GetImportWorker() {
			t.Fatalf("The restart lost the idle session or its checkout: %v", a)
		}
		saved, err := p.Selection(ctx, tx, w.ID, start)
		if err != nil {
			return err
		}
		if saved.GetRequested().GetTaskId() != "next" {
			t.Fatal("The restart lost the second task.")
		}
		w.StartID, w.Resolution = start, saved.Requested
		// A transfer between reservation and dispatch still cancels the start.
		if _, err := tx.Exec(ctx, "UPDATE tasks SET holder_agent_id=$1 WHERE id='next'", f.lead); err != nil {
			return err
		}
		if err := p.ValidateLaunch(ctx, tx, f.machine, start, cmd.GetStartAgent()); err != modelpolicy.ErrAssignment {
			t.Fatalf("A transferred task could dispatch: %v", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE tasks SET holder_agent_id=$1 WHERE id='next'", w.ID); err != nil {
			return err
		}
		if allowed, err := s.CheckCommandModel(ctx, tx, f.machine, cmd); !allowed || err != nil {
			t.Fatalf("Restart refused at dispatch: %v", err)
		}
		return nil
	})
	if !resume {
		return
	}
	f.started(t, w)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		result, err := work.Post(ctx, tx, f.lead, &linkv1.PostRequest{
			Kind: linkv1.PostKind_POST_KIND_REQUEST, ActionRequired: true, ToAgentIds: []string{w.ID}, Text: "Try the commit again.",
		})
		if err != nil {
			return err
		}
		if len(result.WakeOutcomes) != 1 || result.WakeOutcomes[0].GetValidation().GetBinding().GetActiveLaunchId() != w.StartID {
			t.Fatalf("The lead could not reach the resumed builder: %v", result)
		}
		var delivered bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM thread_items WHERE agent_id=$1 AND post_id=$2 AND start_id=$3)", w.ID, result.PostId, w.StartID).Scan(&delivered); err != nil {
			return err
		}
		if !delivered {
			t.Fatal("The message did not reach the new start.")
		}
		return nil
	})
}

// A restart asks who holds the task. An assignment that a refused start cancelled, or that a changed
// classification blocked, does not take the task from its builder.
func TestRestartWithoutActiveAssignmentKeepsHeldTask(t *testing.T) {
	for _, state := range []string{"cancelled", "blocked", "completed"} {
		t.Run(state, func(t *testing.T) {
			eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
				s, p := f.service, f.service.modelPolicy
				work := board.New(f.db, s.registry, nil)
				work.SetModelPolicy(p)
				s.WorkerBoard = work
				var w StartedWorker
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					var err error
					if w, err = s.StartWorker(ctx, tx, f.machine, WorkerStart{LeadID: f.lead, Role: v1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, TaskID: "build"}); err != nil {
						return err
					}
					return p.DispatchAttempt(ctx, tx, w.Resolution.Id)
				})
				report := f.started(t, w)
				held := "claimed"
				switch state {
				case "blocked":
					f.exec(t, "UPDATE tasks SET classification_revision=classification_revision+1 WHERE id='build'")
					f.write(t, func(ctx context.Context, tx *store.Tx) error { return p.InvalidateTask(ctx, tx, "build") })
				case "completed":
					// The review asked for changes while the author could not continue.
					held = "blocked"
					f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", w.ID)
				default:
					f.exec(t, "UPDATE model_policy_assignments SET state='cancelled' WHERE agent_id=$1", w.ID)
				}
				f.exec(t, "UPDATE tasks SET state=$1,holder_agent_id=$2 WHERE id='build'", held, w.ID)
				f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL,worktree_path='/work/printer' WHERE id=$1", w.ID)
				first := w.StartID
				for range 2 {
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						return s.ApplyAgentEnded(ctx, tx, f.machine, report.ended(report.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED))
					})
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						var status, reason, start string
						if err := tx.QueryRow(ctx, "SELECT state,coalesce(failure_reason,''),start_id FROM agents WHERE id=$1", w.ID).Scan(&status, &reason, &start); err != nil {
							return err
						}
						if status != "starting" || start == w.StartID {
							t.Fatalf("The builder that holds the %s task became %s (%s).", held, status, reason)
						}
						saved, err := p.Selection(ctx, tx, w.ID, start)
						if err != nil {
							return err
						}
						w.StartID, w.Resolution = start, saved.Requested
						return p.DispatchAttempt(ctx, tx, saved.Requested.Id)
					})
					report = f.started(t, w)
					f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", w.ID)
				}
				if first == w.StartID {
					t.Fatal("The builder did not start again.")
				}
			})
		})
	}
}
