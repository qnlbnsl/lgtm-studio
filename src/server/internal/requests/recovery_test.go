package requests

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"

	"google.golang.org/protobuf/proto"
)

func TestRecovery(t *testing.T) {
	filingBackends(t, func(t *testing.T, db *store.Store) {
		for _, scenario := range []string{"blank", "repeated", "paused", "writer", "cancelled", "waiting", "usage", "unclaimed", "stopped", "output", "reminder", "ownerStop", "lead", "standalone", "teamDown", "pausedIdle", "permission", "importReview", "heldReview", "reopened", "changed", "failedTurn", "pausedCrash", "unstarted"} {
			t.Run(scenario, func(t *testing.T) {
				f := fixtureOnStore(t, db, nil)
				lead := f.agent(t, "", levelAsk)
				team := f.agent(t, lead.id, levelAsk)
				w := f.agent(t, team.id, levelReadOnly)
				task, sprint := newID(t), newID(t)
				exec := func(query string, args ...any) {
					t.Helper()
					f.write(t, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
				}
				defer exec("UPDATE projects SET archived=true WHERE id=$1", f.project)
				facts, _ := proto.Marshal(&linkv1.Facts{AgentLimit: 8})
				exec("UPDATE machines SET facts=$1 WHERE id=$2", facts, f.machine)
				exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1 OR id=$2", lead.id, team.id)
				exec("UPDATE agents SET role='team_lead' WHERE id=$1", team.id)
				exec("UPDATE agents SET state='starting',run_id=NULL,started_at=NULL,active_turn=NULL,session_id=NULL,holds_folder=true,role='reviewer',task='Review the parser.',harness='codex' WHERE id=$1", w.id)
				exec(`INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 SELECT $3,id,repository_id,1,'Parsing','Read files',1,'build',1,1,$4,'',$2 FROM projects WHERE id=$1`, f.project, make([]byte, 32), sprint, []string{})
				exec("INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,1,'Parser',$3)", team.id, f.project, []string{sprint})
				exec(`INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,holder_agent_id,added_by_owner,last_event_number)
 VALUES($1,$2,$3,1,'Check parser','Check it.',$4,$6,$6,'',1,'claimed',$5,false,1)`, task, f.project, sprint, int32(linkv1.TaskKind_TASK_KIND_REVIEW), w.id, []string{})
				exec("INSERT INTO task_events(task_id,number,kind,agent_id,by_owner) VALUES($1,1,4,$2,false)", task, w.id)
				data, err := proto.Marshal(&webv1.HarnessChoice{Harness: "codex", Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{SignedIn: true, Levels: []webv1.PermissionLevel{levelReadOnly}}}})
				if err != nil {
					t.Fatal(err)
				}
				exec("INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES($1,$2,'codex',true,$3)", newID(t), f.machine, data)
				var policy *modelpolicy.Service
				if scenario == "blank" {
					policy = reviewAssignment(t, f, w, task, sprint, exec)
				}
				restart := func() *agents.Service {
					b := board.New(db, f.registry, nil)
					ps := projects.NewService(db, nil, f.registry, nil, nil, t.Context())
					s := agents.NewService(db, nil, f.registry, filingCommands{f.commands}, ps, nil, t.Context())
					s.WorkerBoard = b
					if scenario == "pausedCrash" {
						s.SetStallHooks(agents.StallHooks{Watch: func(context.Context, machines.Querier) (*webv1.StallWatch, error) {
							return &webv1.StallWatch{On: true, CrashRestarts: 2}, nil
						}})
					}
					if policy != nil {
						s.SetModelPolicy(policy)
						b.SetModelPolicy(policy)
					}
					b.SetWake(s.WakeAgent)
					s.RegisterRequestHooks(agents.RequestHooks{AskOwner: f.service.AskOwner, Waits: f.service.Waits})
					return s
				}
				s := restart()
				fail := func(id, start string) {
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						return s.ApplyAgentStartFailed(ctx, tx, f.machine, &linkv1.AgentStartFailed{AgentId: id, StartId: start, RunId: w.run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, ErrorMessage: agentreports.IdentityUnreadable})
					})
				}
				fail(w.id, w.start)
				switch scenario {
				case "permission":
					exec("UPDATE agents SET state='working',active_turn=last_turn WHERE id=$1", team.id)
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						asked := &linkv1.RequestAsked{AgentId: team.id, StartId: team.start, RunId: team.run, Turn: 1, Request: 1, Body: command("go test")}
						return f.service.ApplyRequestAsked(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: asked}})
					})
				case "changed":
					exec("UPDATE agents SET failure_reason='account_changed' WHERE id=$1", w.id)
					exec("UPDATE thread_items SET note_subject=NULL WHERE agent_id=$1 AND note_kind=14", w.id)
				case "importReview", "heldReview", "reopened":
					exec("UPDATE projects SET import_request_id=$2 WHERE id=$1", f.project, newID(t))
					exec("INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256,end_result_agreed) SELECT project_id,repository_id,'import',workflow_sha256,$2 FROM sprints WHERE id=$1", sprint, scenario != "reopened")
					exec("UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id=$1", task)
					exec("UPDATE sprints SET phase_id='verify' WHERE id=$1", sprint)
					exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'collect','Evidence.',false)", sprint)
					if scenario == "heldReview" {
						exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,2,'verify','Independent review paused. Check the input.',false)", sprint)
					}
				case "ownerStop":
					exec("UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", w.id)
				case "standalone":
					exec("DELETE FROM task_events WHERE task_id=$1", task)
					exec("DELETE FROM tasks WHERE id=$1", task)
				case "lead":
					exec("UPDATE tasks SET state='queued',kind=1,holder_agent_id=NULL WHERE id=$1", task)
				case "teamDown":
					exec("UPDATE agents SET state='stopped' WHERE id=$1", team.id)
					exec("UPDATE agents SET last_output_at=now() WHERE id=$1", w.id)
				case "unstarted":
					exec("UPDATE agents SET state='idle',failure_reason=NULL,failure_before_start=false WHERE id=$1", w.id)
					exec("DELETE FROM thread_items WHERE agent_id=$1 AND kind='note'", w.id)
				case "pausedCrash":
					exec("UPDATE agents SET failure_reason='process_ended' WHERE id=$1", w.id)
					fallthrough
				case "paused":
					exec("UPDATE sprints SET phase_id='paused' WHERE id=$1", sprint)
				case "writer":
					exec("UPDATE agents SET holds_folder=true WHERE id=$1", w.id)
				case "cancelled":
					exec("UPDATE agents SET cancel_requested_turn=last_turn WHERE id=$1", w.id)
				case "waiting":
					if _, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
						t.Fatal(err)
					}
				case "usage":
					exec("UPDATE agents SET failure_reason='quota_exhausted' WHERE id=$1", w.id)
				case "unclaimed":
					exec("UPDATE tasks SET state='queued',holder_agent_id=NULL WHERE id=$1", task)
				case "stopped":
					exec("UPDATE agents SET state='stopped',failure_reason=NULL,failure_before_start=false WHERE id=$1", w.id)
				case "output":
					exec("UPDATE agents SET last_output_at=transaction_timestamp() WHERE id=$1", w.id)
				case "failedTurn":
					exec("UPDATE agents SET state='idle',failure_reason=NULL,failure_before_start=false,last_output_at=transaction_timestamp() WHERE id=$1", w.id)
					exec("UPDATE thread_items SET note_kind=5 WHERE agent_id=$1 AND note_kind=14", w.id)
				case "reminder", "pausedIdle":
					if scenario == "pausedIdle" {
						exec("UPDATE sprints SET phase_id='paused' WHERE id=$1", sprint)
					}
					exec("UPDATE agents SET state='idle',failure_reason=NULL,failure_before_start=false,last_answer_turn=last_turn,last_output_at=transaction_timestamp() WHERE id=$1", w.id)
				}
				now := time.Now()
				sweep := func(at time.Duration) {
					t.Helper()
					s = restart()
					if err := s.Sweep(t.Context(), now.Add(at)); err != nil {
						t.Fatal(err)
					}
				}
				starts := func() []*linkv1.Command {
					var out []*linkv1.Command
					for _, c := range f.commands.commands {
						if c.GetStartAgent() != nil {
							out = append(out, c)
						}
					}
					return out
				}
				sweep(0)
				if len(starts()) != 0 {
					t.Fatal("No delay before retry")
				}
				sweep(time.Minute)
				sweep(time.Minute)
				switch scenario {
				case "blank", "repeated", "standalone":
					if len(starts()) != 1 {
						t.Fatalf("Expected one replacement, got %v", f.commands.commands)
					}
					if scenario == "standalone" {
						return
					}
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						var n int
						if err := tx.QueryRow(ctx, "SELECT count(*) FROM task_events WHERE task_id=$1 AND kind=4 AND agent_id=$2", task, w.id).Scan(&n); err != nil {
							return err
						}
						if n != 2 {
							t.Fatalf("Replacement did not renew the claim (%d assignments)", n)
						}
						return nil
					})
					cmd := starts()[0]
					a := cmd.GetStartAgent()
					if (scenario == "blank" && a.Harness != "claude") || int32(a.PermissionLevel) != int32(levelReadOnly) || a.GetGoal() != "Review the parser." || cmd.Id == w.start {
						t.Fatalf("Changed the review: %v", a)
					}
					if scenario == "blank" {
						f.write(t, func(ctx context.Context, tx *store.Tx) error {
							if ok, err := s.CheckCommandModel(ctx, tx, f.machine, cmd); err != nil || !ok {
								t.Fatalf("Replacement failed validation: %v", err)
							}
							sel, err := policy.Selection(ctx, tx, a.AgentId, cmd.Id)
							if err != nil {
								return err
							}
							r := sel.GetRequested()
							if r.GetTaskId() != task || r.Id != a.GetLaunchPolicy().GetResolutionId() {
								t.Fatal("Review lost its assignment")
							}
							return s.ApplyAgentStarted(ctx, tx, f.machine, &linkv1.AgentStarted{AgentId: a.AgentId, StartId: cmd.Id, RunId: w.run, SessionId: "review", ModelId: a.ModelId, EffortId: a.EffortId, ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}})
						})
						sweep(3 * time.Minute)
						f.write(t, func(ctx context.Context, tx *store.Tx) error {
							var ok bool
							if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a JOIN tasks t ON t.holder_agent_id=a.id WHERE t.id=$1 AND t.state='claimed' AND a.role='reviewer' AND a.state='working' AND a.start_id=$2)`, task, cmd.Id).Scan(&ok); err != nil {
								return err
							}
							if !ok || f.commands.count() != 1 {
								t.Fatalf("Review did not restart alone: %v", f.commands.commands)
							}
							return nil
						})
						// Leave a post while the registry cannot verify this exact
						// process. Restart twice on each side of the result.
						exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", w.id)
						exec("UPDATE sign_in_machines SET state='not_checked' WHERE machine_id=$1", f.machine)
						f.write(t, func(ctx context.Context, tx *store.Tx) error {
							return s.WorkerBoard.WorkerEvent(ctx, tx, team.id, w.id, task, "verification", "Check the parser.", linkv1.PostKind_POST_KIND_BLOCKED)
						})
						sweep(4 * time.Minute)
						if f.commands.count() != 1 {
							t.Fatal("Sent without verification")
						}
						exec("UPDATE sign_in_machines SET state='works' WHERE machine_id=$1", f.machine)
						sweep(5 * time.Minute)
						sweep(6 * time.Minute)
						if f.commands.count() != 2 || f.commands.commands[1].GetPrompt().GetAgentId() != w.id {
							t.Fatalf("Lost or repeated post: %v", f.commands.commands)
						}
						return
					}
					fail(a.AgentId, cmd.Id)
				case "ownerStop", "heldReview", "reopened", "pausedCrash", "paused", "pausedIdle", "permission", "writer", "cancelled", "waiting", "usage":
					sweep(20 * time.Minute)
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						var n int
						if err := tx.QueryRow(ctx, "SELECT count(*) FROM work_recoveries WHERE work_key=$1 OR work_key=$2", "task/"+task+"/1", "review/"+sprint+"/1").Scan(&n); err != nil {
							return err
						}
						if n != 0 {
							t.Fatal("Scheduled a repair for protected work")
						}
						return nil
					})
					if f.commands.count() != 0 {
						t.Fatal("Repaired protected work", f.commands.commands)
					}
					return
				case "reminder", "failedTurn", "unstarted":
					if f.commands.count() != 1 || !strings.Contains(f.commands.commands[0].GetPrompt().GetText(), "finish_task") {
						t.Fatalf("Expected one filing reminder: %v", f.commands.commands)
					}
					exec("UPDATE agents SET state='idle',active_turn=NULL,last_answer_turn=last_turn WHERE id=$1", w.id)
				}
				for i := 2; i <= 20; i += 2 {
					sweep(time.Duration(i) * time.Minute)
					if scenario == "teamDown" {
						exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", lead.id)
						continue
					}
					exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1 OR id=$2", lead.id, team.id)
				}
				var teamCount, projectCount int
				for _, cmd := range f.commands.commands {
					switch cmd.GetPrompt().GetAgentId() {
					case team.id:
						teamCount++
					case lead.id:
						projectCount++
					}
				}
				wantTeam := 1
				if scenario == "teamDown" {
					wantTeam = 0
				}
				if teamCount != wantTeam || projectCount != 1 || len(starts()) > 1 || scenario == "changed" && len(starts()) != 0 {
					t.Fatalf("Expected one notice per lead: %v", f.commands.commands)
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					if scenario == "repeated" {
						var post string
						if err := tx.QueryRow(ctx, "SELECT id FROM posts WHERE project_id=$1 AND event_key LIKE 'supervisor/%' LIMIT 1", f.project).Scan(&post); err != nil {
							return err
						}
						if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='paused' WHERE id=$1", sprint); err != nil {
							return err
						}
						for _, recipient := range []string{team.id, lead.id} {
							if ok, err := board.PendingDelivery(ctx, tx, post, recipient); err != nil || ok {
								t.Fatal("A delayed repair could still wake a paused sprint", err)
							}
						}
					}
					public, err := readPublic(ctx, tx)
					if err != nil {
						return err
					}
					visible := false
					for _, r := range public {
						if (r.GetTaskId() == task || (scenario == "lead" || scenario == "importReview") && r.GetAgentId() == lead.id) && r.State == webv1.RequestState_REQUEST_STATE_OPEN {
							visible = true
						}
					}
					if !visible {
						t.Fatal("Missing from the open requests feed")
					}
					var body []byte
					var count int
					if err := tx.QueryRow(ctx, "SELECT count(*) FROM requests WHERE project_id=$1 AND open", f.project).Scan(&count); err != nil {
						return err
					}
					if count != 1 {
						t.Fatalf("Expected one owner request, got %d", count)
					}
					if err := tx.QueryRow(ctx, "SELECT body FROM requests WHERE agent_id=$1 AND open ", lead.id).Scan(&body); err != nil {
						return err
					}
					q := new(linkv1.QuestionAsked)
					if err := proto.Unmarshal(body, q); err != nil {
						return err
					}
					text := q.Questions[0].Text
					if (scenario != "lead" && scenario != "importReview" && !strings.Contains(text, "Check parser") || scenario == "lead" && !strings.Contains(text, "Parsing")) || !strings.Contains(text, "lead") || scenario == "repeated" && (!strings.Contains(text, "unreadable") || !strings.Contains(text, "replacement")) {
						t.Fatal(text)
					}
					return nil
				})
			})
		}
	})
}

// The author used a different vendor. The reviewer has a bound registry
// account, a dispatched attempt and no observed process when its probe fails.
func reviewAssignment(t *testing.T, f *fixture, w testAgent, task, sprint string, exec func(string, ...any)) *modelpolicy.Service {
	t.Helper()
	id, subject := newID(t), newID(t)
	exec(`INSERT INTO link_connections(machine_id,stream_id,generation,connected_at,last_heard_at,agent_starts_received,start_agent_policy_version)
 VALUES($1,$2,1,now(),now(),true,1)`, f.machine, newID(t))
	exec(`INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,work_area,complexity_reason,state,holder_agent_id,added_by_owner)
 VALUES($1,$2,$3,2,'Parser','Write it.',1,$4,$4,'',2,4,'Parser.','review',$5,false)`, subject, f.project, sprint, []string{}, newID(t))
	exec("UPDATE tasks SET complexity=2,work_area=4,complexity_reason='Parser.',subject_task_id=$2 WHERE id=$1", task, subject)
	exec("INSERT INTO sign_ins(id,harness,name,position,has_token,revision,added_at,secret_changed_at,registry_id,sync_session,document_revision) VALUES($1,'claude','Account',0,true,1,now(),now(),'claude-acp',true,1)", id)
	const model = "claude-sonnet-5-5"
	desc := &webv1.HarnessDescription{SignedIn: true, Levels: []webv1.PermissionLevel{1, 2, 3, 4, 5}, Models: []*webv1.HarnessModel{{Id: model, CanonicalModel: proto.String(model), LaunchTiers: []webv1.ModelLaunchTier{1}, Efforts: []*webv1.HarnessOption{{Id: "medium"}, {Id: "high"}}}}}
	data, _ := proto.Marshal(desc)
	exec("INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description) VALUES($1,'claude',$2,'works',1,1,$3)", id, f.machine, data)
	data, _ = proto.Marshal(&webv1.HarnessChoice{Harness: "claude", Result: &webv1.HarnessChoice_Description{Description: desc}})
	exec("INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES($1,$2,'claude',true,$3)", newID(t), f.machine, data)
	codex := proto.CloneOf(desc)
	codex.Models[0].Id = "gpt-6.1-sol"
	codex.Models[0].CanonicalModel = proto.String("gpt-6.1-sol")
	data, _ = proto.Marshal(&webv1.HarnessChoice{Harness: "codex", Result: &webv1.HarnessChoice_Description{Description: codex}})
	exec("UPDATE harness_choices SET result=$1 WHERE harness='codex' AND machine_id=$2", data, f.machine)
	s := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true,
		Online: func(machine string) bool { return machine == f.machine },
		ReadUsage: func(context.Context, modelpolicy.Querier, string, string, string) (modelpolicy.UsageState, bool, error) {
			return modelpolicy.UsageState{}, false, nil
		},
	})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, work := range []string{subject, task} {
			req, err := s.TaskRequest(ctx, tx, work)
			if err != nil {
				return err
			}
			req.LaunchID, req.AssignmentID = newID(t), newID(t)
			if work == subject {
				req.Request.TargetHarness = "codex"
			}
			r, err := s.ResolveInTx(ctx, tx, req)
			if err != nil {
				return err
			}
			if r.Selection == nil {
				t.Fatalf("Missing selection: %v", r)
			}
			if work == subject {
				if err := s.BindAssignment(ctx, tx, subject, subject, r); err != nil {
					return err
				}
				if err := s.Observe(ctx, tx, subject, subject, &webv1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}); err != nil {
					return err
				}
				continue
			}
			if err := s.BindAssignment(ctx, tx, w.id, w.start, r); err != nil {
				return err
			}
			if err := s.DispatchAttempt(ctx, tx, r.Id); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE agents SET harness='claude',sign_in_id=$2,sign_in_revision=1,model_id=$3,effort_id=$4 WHERE id=$1", w.id, id, r.Selection.ModelId, r.Selection.EffortId)
			return err
		}
		return nil
	})
	return s
}
