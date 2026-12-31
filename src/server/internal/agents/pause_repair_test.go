package agents

import (
	"context"
	"net/http"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const pauseStopped = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED

func TestPauseBeforeDispatch(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		w := f.builder(t)
		var changes []WorkerChange
		f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, c WorkerChange) error {
			changes = append(changes, c)
			return nil
		})
		f.write(t, func(ctx context.Context, tx *store.Tx) error { return ExpectWorkerStart(ctx, tx, w, "queue") })
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", w.ID)
		// The fixture normally simulates the first dispatch.
		f.exec(t, "UPDATE model_policy_attempts SET state='prepared' WHERE resolution_id=$1", w.Resolution.Id)
		f.pause(t, "")
		starts := func() []*linkv1.Command {
			return f.commands(t, func(c *linkv1.Command) bool { return c.GetStartAgent().GetAgentId() == w.ID })
		}
		cmd := starts()[0]
		cmd.Id = w.StartID
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			for _, pending := range []*linkv1.Command{
				cmd,
				{Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{AgentId: w.ID, StartId: w.StartID, Turn: 1}}},
				{Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{AgentId: w.ID, StartId: w.StartID, Item: 1}}},
				{Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{AgentId: w.ID, StartId: w.StartID, Turn: 1}}},
			} {
				if allowed, err := f.service.CheckCommandModel(ctx, tx, f.machine, pending); err != nil {
					return err
				} else if allowed {
					t.Fatalf("The paused command %T was dispatched.", pending.Action)
				}
			}
			return f.service.SettleCommand(ctx, tx, link.Settlement{Command: cmd, MachineID: f.machine, Outcome: link.OutcomeFailed})
		})
		f.end(t, f.report(t, w), pauseStopped)
		f.resume(t, "")
		f.resume(t, "")
		if len(starts()) != 2 || f.shown(t, w.ID).State != v1.AgentState_AGENT_STATE_STARTING || read[string](t, f, "SELECT holder_agent_id FROM tasks WHERE id='build'") != w.ID {
			t.Fatal("The undelivered start did not continue once with its task.")
		}
		start := read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", w.ID)
		if len(changes) != 0 || start == w.StartID {
			t.Fatalf("The pause lost a pending start: %s, %v", start, changes)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, f.machine, &linkv1.AgentStartFailed{AgentId: w.ID, StartId: start, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED})
		})
		if len(changes) != 1 || changes[0].RequestedStart != start || changes[0].QueuedStart != "queue" || changes[0].FailureReason != "folder_changed" {
			t.Fatalf("The resumed failure lost its caller: %v", changes)
		}
	})
}

func TestPauseKeepsFolderAndMessages(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		l, b, person := f.team(t)
		folder := read[string](t, f, "SELECT folder_id FROM projects WHERE id=$1", f.project)
		f.pause(t, "")
		if f.shown(t, person).CanResume {
			t.Error("A manually stopped agent offers Resume under a pause.")
		}
		send := func(text string) {
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				d, e := f.service.DeliverMessage(ctx, tx, f.machine, b.agent, ownerMessage, text)
				if e == nil && !d.waiting {
					t.Error("The message did not wait.")
				}
				return e
			})
		}
		send("Before the stop.")
		f.end(t, b, pauseStopped)
		f.end(t, l, pauseStopped)
		send("After the stop.")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SendNotice(ctx, tx, f.machine, b.agent, b.agent, "A change is ready.")
		})
		if n := read[int](t, f, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1", b.agent); n != 1 {
			t.Fatal("The notice was consumed during the pause.")
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := projects.ReserveLeadFolder(ctx, tx, folder, recordsID(t), recordsID(t)); err == nil {
				t.Fatal("Another lead took the paused checkout.")
			}
			return nil
		})
		real := f.service.commands
		f.service.commands = awayLink{real}
		header := make(http.Header)
		header.Set(store.RequestKeyHeader, actionKey(t))
		err := f.service.writeAgentAction(t.Context(), header, lgtmv1connect.AgentServiceSendMessageProcedure, b.agent, new(v1.SendMessageResponse),
			func(ctx context.Context, tx *store.Tx, m machines.Machine, lead actionLead) error {
				_, err := f.service.deliverMessageWith(ctx, tx, m.ID, lead, ownerMessage, "While offline.", nil, false, true)
				return err
			})
		if err != nil {
			t.Fatal(err)
		}
		f.resume(t, "")
		f.resume(t, "")
		same(t, "While offline", f.resumed(t))
		f.service.commands = real
		for range 2 {
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.AgentStartsApplied(ctx, tx, f.machine, &linkv1.AgentStarts{})
			})
		}
		same(t, "After reconnecting", f.resumed(t), l.agent, b.agent)
		if n := read[int](t, f, "SELECT count(*) FROM agent_waiting_messages m JOIN agents a ON a.id=m.agent_id AND a.start_id=m.start_id WHERE a.id=$1", b.agent); n != 3 {
			t.Errorf("%d messages survived", n)
		}
	})
}

func TestPauseAfterRetirement(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b, _ := f.team(t)
		outbox := f.service.commands.(interface{ RegisterPart(link.PartHooks) error })
		if err := outbox.RegisterPart(link.PartHooks{
			CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
				link.CommandStopAgent: f.service.SettleCommand,
			},
		}); err != nil {
			t.Fatal(err)
		}
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", b.agent)
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			m, err := f.service.registry.Lock(ctx, tx, f.machine)
			if err != nil {
				return err
			}
			return f.service.requestStop(ctx, tx, m, actionLead{agentID: b.agent, startID: &b.start, state: "idle", finished: true, keepCheckout: true})
		})
		f.pause(t, "")
		f.end(t, b, pauseStopped)
		f.resume(t, "")
		same(t, "The retiring worker", f.resumed(t))
		if f.shown(t, b.agent).State != v1.AgentState_AGENT_STATE_STOPPED {
			t.Error("The retirement was undone.")
		}
	})
}

func TestPauseSurvivesSweeps(t *testing.T) {
	t.Parallel()
	for _, idle := range []bool{true, false} {
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			_, b, _ := f.team(t)
			if idle {
				f.asTeam(t, b.agent)
				f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", b.agent)
				f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", b.agent)
				f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
			}
			f.pause(t, "")
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				m, err := f.service.registry.Lock(ctx, tx, f.machine)
				if err != nil {
					return err
				}
				now := time.Now().Add(2 * time.Hour)
				rules := stallRules{on: true, worker: time.Minute, replaceAfter: 1, teamIdle: time.Hour}
				if err = f.service.watchSilence(ctx, tx, m, now, rules); err != nil {
					return err
				}
				return f.service.watchIdleTeams(ctx, tx, m, now, rules)
			})
			if by := read[string](t, f, "SELECT owner_requested_by FROM agent_stop_intents WHERE agent_id=$1", b.agent); by != stopOwnerPaused {
				t.Errorf("The sweep changed the pause to %s.", by)
			}
			f.end(t, b, pauseStopped)
			f.resume(t, "")
			same(t, "After the sweep", f.resumed(t), b.agent)
		})
	}
}

const childBuilder = "0190a000-0000-7000-8000-0000000000b2"

func (f *stoppedStartFixture) anotherBuilder(t *testing.T, lead string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
VALUES ($5,$1,$2,'Another','claude',1,'working',true,$4,'r',1,1,1,1,1,'builder',$3,'Build.')`, f.project, f.machine, lead, recordsID(t), childBuilder)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES ($1,1,1,transaction_timestamp(),1,'user','Build.')", childBuilder)
		return err
	})
}

func TestPauseImportLimit(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b, team := f.team(t)
		f.exec(t, "UPDATE projects SET kind='import',branch='topic',merge_target='main',import_request_id='import',import_extras=$2 WHERE id=$1", f.project, `{"resourceUsage":"low"}`)
		f.exec(t, "UPDATE link_connections SET resource_window=1 WHERE machine_id=$1", f.machine)
		f.exec(t, `INSERT INTO project_stages(project_id,repository_id,phase_id,end_result_agreed,workflow_sha256)
SELECT project_id,repository_id,'import',true,workflow_sha256 FROM sprints WHERE id='sprint'`)
		f.asTeam(t, team)
		f.exec(t, "UPDATE agents SET started_by_agent_id=$1 WHERE id=$2", team, b.agent)
		f.pause(t, team)
		f.end(t, b, pauseStopped)
		f.anotherBuilder(t, f.lead)
		f.resume(t, team)
		same(t, "While full", f.resumed(t))
		f.exec(t, "UPDATE agents SET state='stopped',holds_folder=false,active_turn=NULL WHERE id=$1", childBuilder)
		if err := f.service.Sweep(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		same(t, "When a place opened", f.resumed(t), b.agent)
	})
}

func TestPauseIdleQuestion(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b, _ := f.team(t)
		f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", b.agent)
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", b.agent)
		var ended string
		f.service.RegisterRequestHooks(RequestHooks{StartEnded: func(_ context.Context, _ *store.Tx, id, start, reason string) error { ended = reason; return nil }, Waits: func(context.Context, machines.Querier, []string) (map[string][]RequestWait, error) {
			return map[string][]RequestWait{b.agent: {{ID: "question", Question: true, Open: 1}}}, nil
		}})
		f.pause(t, "")
		f.end(t, b, pauseStopped)
		if ended != pausedReason {
			t.Fatalf("The question was closed with reason %q.", ended)
		}
		f.resume(t, "")
		same(t, "The idle agent", f.resumed(t), b.agent)
		if got := read[string](t, f, "SELECT task_id FROM model_policy_assignments WHERE agent_id=$1 AND state='active'", b.agent); got != "" {
			t.Fatal("A finished claim was restored.")
		}
	})
}

func TestPauseTeamStillWorking(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		l, b, _ := f.team(t)
		f.asTeam(t, b.agent)
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.anotherBuilder(t, b.agent)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.StopWorker(ctx, tx, f.machine, l.agent, b.agent)
		})
		f.end(t, b, pauseStopped)
		if f.shown(t, b.agent).Finished {
			t.Error("A team with a working builder is finished.")
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			names, e := f.service.PauseTeams(ctx, tx, l.agent, "", false)
			if len(names) != 1 {
				t.Error("Pause skipped the working team.")
			}
			return e
		})
		if read[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id=$1", childBuilder) != 1 {
			t.Error("The builder was not stopped.")
		}
	})
}

func TestFinishedTeamReopensOnTurn(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		l, team, _ := f.team(t)
		f.asTeam(t, team.agent)
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.anotherBuilder(t, team.agent)
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", childBuilder)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.StopWorker(ctx, tx, f.machine, l.agent, team.agent)
		})
		f.end(t, team, pauseStopped)
		if !f.shown(t, team.agent).Finished {
			t.Fatal("The team did not finish.")
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.DeliverMessage(ctx, tx, f.machine, childBuilder, ownerMessage, "Check the result.")
			return err
		})
		if f.shown(t, team.agent).Finished {
			t.Fatal("The team stayed finished after its builder took a turn.")
		}
	})
}

func TestIdleTeamKeepsOpenWork(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, team, _ := f.team(t)
		f.asTeam(t, team.agent)
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", team.agent)
		check := func(what string) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				m, err := f.service.registry.Lock(ctx, tx, f.machine)
				if err != nil {
					return err
				}
				return f.service.watchIdleTeams(ctx, tx, m, time.Now().Add(2*time.Hour), stallRules{teamIdle: time.Hour})
			})
			if read[int](t, f, "SELECT count(*) FROM agent_stop_intents WHERE agent_id=$1", team.agent) != 0 {
				t.Fatalf("The team stopped during %s.", what)
			}
		}
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.exec(t, "UPDATE tasks SET state='blocked',holder_agent_id=$1 WHERE id='build'", team.agent)
		check("a blocked task")
		f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL")
		f.service.RegisterRequestHooks(RequestHooks{Waits: func(context.Context, machines.Querier, []string) (map[string][]RequestWait, error) {
			return map[string][]RequestWait{team.agent: {{ID: "question", Question: true, Open: 1}}}, nil
		}})
		check("a pending question")
		f.service.RegisterRequestHooks(RequestHooks{})
		f.exec(t, "UPDATE projects SET kind='import',branch='topic',merge_target='main',import_request_id='import' WHERE id=$1", f.project)
		f.exec(t, "UPDATE sprints SET phase_id='execute'")
		check("an unfinished import sprint")
	})
}
