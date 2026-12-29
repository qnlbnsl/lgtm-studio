package requests

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// builder is an agent of the team that has the task and is idle or ended.
func (f *stallFixture) builder(t *testing.T, state string) testAgent {
	t.Helper()
	w := f.agent(t, f.team.id, levelAsk)
	f.exec(t, "UPDATE agents SET state=$2,active_turn=NULL,failure_reason=CASE WHEN $2='failed' THEN 'process_ended' END WHERE id=$1", w.id, state)
	f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$2 WHERE id=$1", f.task, w.id)
	return w
}

// resumable lets Studio resume an agent.
func (f *stallFixture) resumable(t *testing.T, ids ...string) {
	t.Helper()
	f.exec(t, "UPDATE agents SET harness='codex' WHERE id=ANY($1)", ids)
	choice, _ := proto.Marshal(&webv1.HarnessChoice{Harness: "codex", Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{SignedIn: true, Levels: []webv1.PermissionLevel{levelAsk}}}})
	f.exec(t, "INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES($1,$2,'codex',true,$3)", newID(t), f.machine, choice)
}

// addMachine adds a connected machine.
func (f *stallFixture) addMachine(t *testing.T) (id string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		machine, err := f.registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "Second machine", TokenID: newID(t)})
		if err != nil {
			return err
		}
		id = machine.ID
		return f.registry.SetApproved(ctx, tx, machine.ID, machine.ID)
	})
	f.commands.setHeld(id, true)
	return id
}

// nextTeam adds a sprint with a team of its own and a task.
func (f *stallFixture) nextTeam(t *testing.T, number int) (team testAgent, sprint, task string) {
	t.Helper()
	team, sprint, task = f.agent(t, f.lead.id, levelAsk), newID(t), newID(t)
	f.exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", team.id)
	f.idle(t)
	f.addSprint(t, sprint, number, team.id)
	f.addTask(t, task, sprint)
	return team, sprint, task
}

func (f *stallFixture) waitFor(t *testing.T, by string, req *linkv1.WaitForWorkRequest) (err error) {
	t.Helper()
	req.Reason = "It needs the other work."
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err = board.New(f.db, f.registry, nil).WaitForWork(ctx, tx, by, req)
		return nil
	})
	return err
}

// started counts the starts that Studio sent for an agent.
func (f *stallFixture) started(id string) (n int) {
	for _, c := range f.commands.commands {
		if c.GetStartAgent().GetAgentId() == id {
			n++
		}
	}
	return n
}

// When nothing in a project moves and no person paused it, a notice exists after half an hour. When its work
// moves, is paused, finished or waits on purpose for work that moves, none exists.
func TestStallNoticeRules(t *testing.T) {
	slots := make(chan struct{}, 8)
	pauseTeam := func(t *testing.T, f *stallFixture, team string) {
		f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,$2,$3)", f.project, team, f.now)
	}
	for name, run := range map[string]func(*testing.T, *stallFixture){
		"listOnAwayRunner": func(t *testing.T, f *stallFixture) {
			f.importing(t)
			w := f.builder(t, "idle")
			f.drawings = []string{w.id}
			f.quiet(t, 0, time.Hour)
			f.want(t, 0, 0, "While the list is drawn")
			f.commands.setHeld(f.machine, false)
			f.quiet(t, time.Hour, time.Hour+29*time.Minute)
			f.want(t, 0, 0, "Less than half an hour")
			f.quiet(t, time.Hour+30*time.Minute, 4*time.Hour)
			f.want(t, 1, 1, "The list needs the runner that is away")
			f.wantStalled(t, "The list needs the runner that is away", "machine/"+f.project+"/"+f.machine)
		},
		"listNeedsMachineOfLead": func(t *testing.T, f *stallFixture) {
			f.importing(t)
			w := f.builder(t, "idle")
			f.exec(t, "UPDATE agents SET machine_id=$2 WHERE id=ANY($1)", []string{w.id, f.team.id}, f.addMachine(t))
			f.drawings = []string{w.id}
			f.commands.setHeld(f.machine, false)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "The machine of the project lead is away")
			f.wantStalled(t, "The machine of the project lead is away", "machine/"+f.project+"/"+f.machine)
		},
		"runOnOtherMachine": func(t *testing.T, f *stallFixture) {
			f.importing(t)
			w := f.builder(t, "idle")
			f.exec(t, "UPDATE agents SET machine_id=$2 WHERE id=ANY($1)", []string{w.id, f.team.id}, f.addMachine(t))
			f.pending = []string{w.id}
			f.commands.setHeld(f.machine, false)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 0, 0, "A test run on the connected machine moves")
		},
		"circleOfSprints": func(t *testing.T, f *stallFixture) {
			_, sprint, _ := f.nextTeam(t, 2)
			f.exec(t, "UPDATE sprints SET depends_on=$2 WHERE id=$1", sprint, []string{f.sprint})
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{SprintId: &f.sprint, ForSprintId: &sprint}); err == nil || !strings.Contains(err.Error(), "The awaited work waits for this work.") {
				t.Fatalf("The circle gave %v", err)
			}
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{TaskId: &f.task, ForSprintId: &sprint}); err == nil {
				t.Fatal("A task waits for a sprint that needs its own sprint")
			}
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The refused wait")
		},
		"circleOfTasks": func(t *testing.T, f *stallFixture) {
			_, sprint, task := f.nextTeam(t, 2)
			_, last, lastTask := f.nextTeam(t, 3)
			f.exec(t, "UPDATE tasks SET depends_on=$2 WHERE id=$1", task, []string{f.task})
			f.exec(t, "UPDATE tasks SET depends_on=$2 WHERE id=$1", lastTask, []string{task})
			for name, req := range map[string]*linkv1.WaitForWorkRequest{
				"task for task":     {TaskId: &f.task, ForTaskId: &task},
				"task for sprint":   {TaskId: &f.task, ForSprintId: &last},
				"sprint for task":   {SprintId: &f.sprint, ForTaskId: &lastTask},
				"sprint for sprint": {SprintId: &f.sprint, ForSprintId: &sprint},
			} {
				if err := f.waitFor(t, f.lead.id, req); err == nil {
					t.Errorf("%s closed a circle", name)
				}
			}
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{TaskId: &lastTask, ForTaskId: &f.task}); err != nil {
				t.Errorf("A wait along the dependencies gave %v", err)
			}
		},
		"dependencyAfterWait": func(t *testing.T, f *stallFixture) {
			_, sprint, _ := f.nextTeam(t, 2)
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{SprintId: &f.sprint, ForSprintId: &sprint}); err != nil {
				t.Fatal(err)
			}
			f.exec(t, "UPDATE sprints SET depends_on=$2 WHERE id=$1", sprint, []string{f.sprint})
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "A dependency closed the circle later")
			f.wantStalled(t, "A dependency closed the circle later", "lead/"+f.sprint)
		},
		"crashDuringWait": func(t *testing.T, f *stallFixture) {
			team, sprint, _ := f.nextTeam(t, 2)
			f.crashes = 3
			f.exec(t, "DELETE FROM tasks WHERE sprint_id=$1", sprint)
			w := f.builder(t, "failed")
			f.resumable(t, w.id)
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{TaskId: &f.task, ForSprintId: &sprint}); err != nil {
				t.Fatal(err)
			}
			f.work(t, team.id)
			f.writing = []string{team.id}
			for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
				f.sweep(t, at)
			}
			if n := f.started(w.id); n != 0 {
				t.Fatalf("Studio started an agent %d times whose work waits", n)
			}
			f.exec(t, "DELETE FROM work_waits")
			f.sweep(t, 10*time.Minute)
			if n := f.started(w.id); n != 1 {
				t.Fatalf("After the wait Studio started the agent %d times", n)
			}
		},
		"queuedStart": func(t *testing.T, f *stallFixture) {
			f.queueStart(t, f.team.id, "task:"+f.task+":"+f.team.id)
			// An agent of another project has the place.
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET project_id='other',role='lead',started_by_agent_id=NULL,task=NULL WHERE id=$1", other.id)
			f.writing = []string{other.id}
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 0, 0, "A start that waits for a place")
			if n := f.commands.count(); n != 0 {
				t.Fatalf("Studio woke a lead that has nothing to do: %v", f.commands.commands)
			}
			f.writing = nil
			f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id)
			f.quiet(t, 2*time.Hour, 3*time.Hour)
			f.want(t, 1, 1, "Nothing can free the place")
			f.exec(t, "UPDATE agents SET state='working',active_turn=last_turn WHERE id=$1", other.id)
			f.writing = []string{other.id}
			f.sweep(t, 181*time.Minute)
			f.want(t, 1, 0, "The start waits for a place again")
		},
		"pausedTeam": func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 50*time.Minute)
			f.want(t, 1, 1, "A stall")
			pauseTeam(t, f, f.team.id)
			f.sweep(t, 51*time.Minute)
			f.want(t, 1, 0, "The team is paused")
			f.quiet(t, 52*time.Minute, 2*time.Hour)
			f.want(t, 1, 0, "While the team is paused")
			f.exec(t, "DELETE FROM project_pauses")
			f.quiet(t, 2*time.Hour, 3*time.Hour)
			f.want(t, 2, 1, "A stall after the pause")
		},
		"pausedTeamOnAwayRunner": func(t *testing.T, f *stallFixture) {
			f.builder(t, "stopped")
			f.quiet(t, 0, 50*time.Minute)
			f.commands.setHeld(f.machine, false)
			f.quiet(t, 51*time.Minute, 2*time.Hour)
			f.wantStalled(t, "A stall whose machine went away", "machine/"+f.project+"/"+f.machine, "task/"+f.task)
			pauseTeam(t, f, f.team.id)
			f.sweep(t, 2*time.Hour+time.Minute)
			f.want(t, 1, 0, "The team is paused")
		},
		"stoppedByPerson": func(t *testing.T, f *stallFixture) {
			w := f.builder(t, "failed")
			f.quiet(t, 0, 50*time.Minute)
			f.want(t, 1, 1, "A stall")
			f.exec(t, "UPDATE agents SET state='stopped',failure_reason=NULL,owner_stopped_start=start_id WHERE id=$1", w.id)
			f.sweep(t, 51*time.Minute)
			f.want(t, 1, 0, "A person stopped the agent")
		},
		"waitEndsBesidePause": func(t *testing.T, f *stallFixture) {
			team, sprint, _ := f.nextTeam(t, 2)
			paused, _, _ := f.nextTeam(t, 3)
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{SprintId: &sprint, ForSprintId: &f.sprint}); err != nil {
				t.Fatal(err)
			}
			pauseTeam(t, f, paused.id)
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", f.sprint)
			f.sweep(t, 0)
			if wakes := f.wakes(team.id); len(wakes) != 1 || !strings.Contains(wakes[0], "The wait of Parsing") {
				t.Fatalf("The wait did not end: %q", wakes)
			}
		},
		"browserComesBack": func(t *testing.T, f *stallFixture) {
			f.verifying(t, "The browser is away.")
			f.exec(t, "INSERT INTO import_browser_waits(sprint_id,submission,attempts,waiting) VALUES($1,1,1,1)", f.sprint)
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The browser is away")
			f.exec(t, "UPDATE import_browser_waits SET waiting=0")
			f.sweep(t, 61*time.Minute)
			f.want(t, 1, 0, "The browser is back")
			f.output(t, "verify", board.IncompleteReview+"Verification stalled. The browser is away again.", f.now.Add(61*time.Minute))
			f.exec(t, "UPDATE import_browser_waits SET waiting=1")
			f.quiet(t, 62*time.Minute, 3*time.Hour)
			f.want(t, 1, 1, "The browser is away again for the same submission")
			f.exec(t, "UPDATE import_browser_waits SET waiting=0")
			f.sweep(t, 181*time.Minute)
			f.output(t, "collect", "New evidence.", f.now.Add(3*time.Hour))
			f.exec(t, "UPDATE import_browser_waits SET waiting=1")
			f.quiet(t, 182*time.Minute, 5*time.Hour)
			f.want(t, 2, 1, "The browser is away for the next submission")
		},
		"folderReleased": func(t *testing.T, f *stallFixture) {
			w := f.builder(t, "failed")
			f.exec(t, "UPDATE agents SET failure_reason='process_not_reported',holds_folder=true WHERE id=$1", w.id)
			f.quiet(t, 0, time.Hour)
			f.want(t, 1, 1, "The folder is held")
			f.wantStalled(t, "The folder is held", "folder/"+w.id)
			f.exec(t, "UPDATE agents SET holds_folder=false WHERE id=$1", w.id)
			f.sweep(t, 61*time.Minute)
			f.want(t, 1, 1, "The folder is free")
			f.wantStalled(t, "The folder is free", "task/"+f.task)
			f.wantState(t, "The folder is free", causeErrored, actResume, w.id, w.id)
			f.quiet(t, 62*time.Minute, 4*time.Hour)
			f.want(t, 1, 1, "Nobody took the work")
			if len(f.wakes(f.team.id)) == 0 {
				t.Fatal("The lead did not hear of the work")
			}
		},
		"finishedOnAwayRunner": func(t *testing.T, f *stallFixture) {
			f.importing(t)
			f.quiet(t, 0, 50*time.Minute)
			f.want(t, 1, 1, "A stall")
			f.commands.setHeld(f.machine, false)
			f.exec(t, "UPDATE projects SET import_status=2 WHERE id=$1", f.project)
			f.sweep(t, 51*time.Minute)
			f.want(t, 1, 0, "The import is finished")
		},
		"importLeadErrored": func(t *testing.T, f *stallFixture) {
			f.defining(t)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", f.lead.id)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "The lead of a definition errored")
			f.wantStalled(t, "The lead of a definition errored", "import/"+f.lead.id)
		},
		"silentHolder": func(t *testing.T, f *stallFixture) {
			w := f.builder(t, "idle")
			f.hang(t, w.id)
			f.quiet(t, 0, 30*time.Minute)
			f.want(t, 0, 0, "Before the silence and the half hour passed")
			f.quiet(t, 31*time.Minute, 2*time.Hour)
			f.want(t, 1, 1, "The agent of the only task is silent")
			f.wantState(t, "The agent of the only task is silent", webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_SILENT, actWake, w.id, f.team.id)
		},
		"silentTeamLead": func(t *testing.T, f *stallFixture) {
			f.hang(t, f.team.id)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "The team lead is silent")
			f.wantState(t, "The team lead is silent", webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_SILENT, actNone, f.team.id, "")
		},
		"blockedTask": func(t *testing.T, f *stallFixture) {
			f.builder(t, "idle")
			f.exec(t, "UPDATE tasks SET state='blocked' WHERE id=$1", f.task)
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 1, 1, "Nobody resolves a blocked task")
		},
	} {
		for _, backend := range filingDatabases {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				t.Cleanup(func() { <-slots })
				run(t, newStallFixture(t, backend))
			})
		}
	}
}

// queueStart stores a start that waits for a place.
func (f *stallFixture) queueStart(t *testing.T, lead, work string) {
	t.Helper()
	f.exec(t, "INSERT INTO workflow_copies(sha256,body) VALUES($1,$1)", make([]byte, 32))
	f.exec(t, `INSERT INTO workflow_runs(id,project_id,number,workflow_id,workflow_scope,workflow_repository_id,workflow_version,workflow_sha256,state,started_at,root_run_id)
 VALUES('run',$1,1,'one','global','',1,$2,'open',$3,'run')`, f.project, make([]byte, 32), f.now)
	f.exec(t, `INSERT INTO workflow_queued_starts(id,run_id,machine_id,lead_agent_id,place,work,request,state,reason,queued_at)
 VALUES('start','run',$1,$2,'builder',$3,$4,'waiting',$6,$5)`, f.machine, lead, work, []byte{}, f.now, workflow.MachineFull)
}

// The action of an old notice acts only on what the notice showed, and changes nothing otherwise.
func TestStaleStallAction(t *testing.T) {
	restart := func(t *testing.T, f *stallFixture, id, state string) {
		f.exec(t, "UPDATE agents SET start_id=$2,state=$3,failure_reason=CASE WHEN $3='failed' THEN 'process_ended' END WHERE id=$1", id, newID(t), state)
	}
	for name, stale := range map[string]func(t *testing.T, f *stallFixture, w testAgent){
		"stoppedByPerson": func(t *testing.T, f *stallFixture, w testAgent) {
			// The agent was resumed, and then a person stopped it.
			restart(t, f, w.id, "stopped")
			f.exec(t, "UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", w.id)
		},
		"stopOfSameStart": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", w.id)
		},
		"erroredAgain": func(t *testing.T, f *stallFixture, w testAgent) { restart(t, f, w.id, "failed") },
		"reassigned": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "UPDATE agents SET harness='codex' WHERE id=$1", f.builder(t, "failed").id)
		},
		"claimedAgain": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner) VALUES($1,1,4,$2,false),($1,2,3,$2,false)", f.task, w.id)
		},
		"pausedProject": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,'',$2)", f.project, f.now)
		},
		"pausedTeam": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,$2,$3)", f.project, f.team.id, f.now)
		},
		"pausedSprint": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "UPDATE sprints SET phase_id='paused' WHERE id=$1", f.sprint)
		},
		"finished": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id=$1", f.task)
		},
		"finishedSprint": func(t *testing.T, f *stallFixture, w testAgent) {
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", f.sprint)
		},
		"waits": func(t *testing.T, f *stallFixture, w testAgent) {
			_, sprint, _ := f.nextTeam(t, 2)
			if err := f.waitFor(t, f.lead.id, &linkv1.WaitForWorkRequest{TaskId: &f.task, ForSprintId: &sprint}); err != nil {
				t.Fatal(err)
			}
		},
		"asks": func(t *testing.T, f *stallFixture, w testAgent) {
			if _, err := f.askOwner(t, f.team, &linkv1.AskOwnerRequest{Question: "Which input?", TaskId: &f.task}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		for _, backend := range filingDatabases {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				f := newStallFixture(t, backend)
				w := f.builder(t, "failed")
				f.resumable(t, w.id)
				f.quiet(t, 0, 50*time.Minute)
				f.wantState(t, "The builder errored", causeErrored, actResume, w.id, w.id)
				old := f.shown(t, actResume)
				stale(t, f, w)
				before, wakes := f.state(t), f.commands.count()
				if _, err := f.actOn(t, old, "stale"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "The work moved in the meantime.") {
					t.Fatalf("The stale action gave %v", err)
				}
				if after := f.state(t); after != before || f.commands.count() != wakes || len(f.starts) != 0 {
					t.Fatalf("The stale action changed something: %s, before %s", after, before)
				}
			})
		}
	}
}

// state describes the agents, the tasks and the notice.
func (f *stallFixture) state(t *testing.T) (state string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, query := range []string{
			"SELECT id||' '||state||' '||start_id||' '||last_turn::text FROM agents WHERE project_id=$1 ORDER BY id",
			"SELECT id||' '||state||' '||coalesce(holder_agent_id,'') FROM tasks WHERE project_id=$1 ORDER BY id",
			"SELECT work_key||' '||revision FROM stalled_work WHERE project_id=$1 ORDER BY work_key",
		} {
			rows, err := tx.Query(ctx, query, f.project)
			if err != nil {
				return err
			}
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					return err
				}
				state += line + "\n"
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	return state
}

// A lead errors, another person resumes it, and its owner stops it. The Resume of the old notice starts nothing.
func TestStaleResumeOfStoppedLead(t *testing.T) {
	for _, backend := range filingDatabases {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			f := newStallFixture(t, backend)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", f.team.id)
			f.resumable(t, f.team.id)
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "The team lead errored", causeErrored, actResume, f.team.id, f.team.id)
			old := f.shown(t, actResume)
			f.exec(t, "UPDATE agents SET state='stopped',failure_reason=NULL,start_id=$2,owner_stopped_start=$2 WHERE id=$1", f.team.id, newID(t))
			before := f.state(t)
			if _, err := f.actOn(t, old, "stale"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "The work moved in the meantime.") {
				t.Fatalf("The stale action gave %v", err)
			}
			if after := f.state(t); after != before || f.started(f.team.id) != 0 {
				t.Fatalf("The stale action changed something: %s, before %s", after, before)
			}
		})
	}
}
