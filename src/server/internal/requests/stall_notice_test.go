package requests

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"

	"google.golang.org/protobuf/proto"
)

// stallFixture is a project with a lead and one team whose sprint has a task that nobody took.
// Every agent is idle.
type stallFixture struct {
	*fixture
	lead, team   testAgent
	sprint, task string
	now          time.Time
	pending      []string // agents that wait for a queued list
}

func newStallFixture(t *testing.T, backend string) *stallFixture {
	t.Helper()
	f := &stallFixture{fixture: fixtureOnStore(t, filingStore(t, backend), nil), sprint: newID(t), task: newID(t), now: time.Now()}
	f.lead = f.agent(t, "", levelAsk)
	f.team = f.agent(t, f.lead.id, levelAsk)
	facts, _ := proto.Marshal(&linkv1.Facts{AgentLimit: 8})
	f.exec(t, "UPDATE machines SET facts=$1 WHERE id=$2", facts, f.machine)
	f.exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", f.team.id)
	f.idle(t)
	f.addSprint(t, f.sprint, 1, f.team.id)
	f.addTask(t, f.task, f.sprint)
	return f
}

func (f *stallFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
}

func (f *stallFixture) addSprint(t *testing.T, id string, number int, team string) {
	t.Helper()
	f.exec(t, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 SELECT $3,id,repository_id,$5,'Parsing','Read files',1,'build',1,$6,$4,'',$2 FROM projects WHERE id=$1`, f.project, make([]byte, 32), id, []string{}, number, float64(number))
	f.exec(t, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,$3,'Parser',$4)", team, f.project, number, []string{id})
}

func (f *stallFixture) addTask(t *testing.T, id, sprint string) {
	t.Helper()
	f.exec(t, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,last_event_number)
 VALUES($1,$2,$3,1,'Write parser','Write it.',1,$4,$4,'',1,'queued',false,0)`, id, f.project, sprint, []string{})
}

// importing turns the project into an import whose approved work runs.
func (f *stallFixture) importing(t *testing.T) {
	t.Helper()
	f.exec(t, "UPDATE projects SET import_request_id=$2 WHERE id=$1", f.project, newID(t))
	f.exec(t, "INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256,end_result_agreed) SELECT project_id,repository_id,'import',workflow_sha256,true FROM sprints WHERE id=$1", f.sprint)
}

func (f *stallFixture) work(t *testing.T, id string) {
	t.Helper()
	f.exec(t, "UPDATE agents SET state='working',active_turn=last_turn WHERE id=$1", id)
}

func (f *stallFixture) idle(t *testing.T) {
	t.Helper()
	f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE project_id=$1", f.project)
}

// sweep runs one sweep in a new service, as after a restart of the server.
func (f *stallFixture) sweep(t *testing.T, at time.Duration) {
	t.Helper()
	b := board.New(f.db, f.registry, nil)
	s := agents.NewService(f.db, nil, f.registry, filingCommands{f.commands}, projects.NewService(f.db, nil, f.registry, nil, nil, t.Context()), nil, t.Context())
	s.WorkerBoard = b
	s.SetStallHooks(agents.StallHooks{PendingRuns: []agents.RunPending{testruns.RunPending, func(_ context.Context, _ *store.Tx, ids []string) (bool, error) {
		return slices.ContainsFunc(f.pending, func(id string) bool { return slices.Contains(ids, id) }), nil
	}}})
	b.SetWake(s.WakeAgent)
	s.RegisterRequestHooks(agents.RequestHooks{AskOwner: f.service.AskOwner, CloseRecovery: f.service.CloseRecovery, AutomaticRefusal: f.service.AutomaticRefusal, Waits: f.service.Waits})
	if err := s.Sweep(t.Context(), f.now.Add(at)); err != nil {
		t.Fatal(err)
	}
}

// quiet sweeps each minute of the span. Each woken agent ends its turn without a result.
func (f *stallFixture) quiet(t *testing.T, from, to time.Duration) {
	t.Helper()
	for at := from; at <= to; at += time.Minute {
		f.sweep(t, at)
		f.idle(t)
	}
}

// notices counts the stall notices that the owner ever got, and those that are open.
func (f *stallFixture) notices(t *testing.T) (all, open int) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, "SELECT body,open FROM requests WHERE project_id=$1 AND by_tool", f.project)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var body []byte
			var isOpen bool
			if err := rows.Scan(&body, &isOpen); err != nil {
				return err
			}
			q := new(linkv1.QuestionAsked)
			if err := proto.Unmarshal(body, q); err != nil {
				return err
			}
			if strings.Contains(q.Questions[0].Text, " is stalled. ") {
				all++
				if isOpen {
					open++
				}
			}
		}
		return rows.Err()
	})
	return all, open
}

func (f *stallFixture) want(t *testing.T, all, open int, why string) {
	t.Helper()
	if a, o := f.notices(t); a != all || o != open {
		t.Fatalf("%s: the owner got %d notices with %d open, want %d with %d open", why, a, o, all, open)
	}
}

// wakes returns the texts that Studio sent to an agent.
func (f *stallFixture) wakes(id string) (texts []string) {
	for _, c := range f.commands.commands {
		if p := c.GetPrompt(); p != nil && p.AgentId == id {
			texts = append(texts, p.Text)
		}
	}
	return texts
}

func TestStallNotice(t *testing.T) {
	slots := make(chan struct{}, 8)
	// Each hold keeps the project moving, or leaves it with a question, until the returned function ends it.
	holds := map[string]func(*testing.T, *stallFixture) func(){
		"working": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			return func() { f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id) }
		},
		"starting": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET state='starting',active_turn=NULL WHERE id=$1", other.id)
			return func() { f.exec(t, "UPDATE agents SET state='stopped' WHERE id=$1", other.id) }
		},
		"queuedList": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id)
			f.pending = []string{other.id}
			return func() { f.pending = nil }
		},
		"question": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id)
			if _, err := f.askOwner(t, other, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
				t.Fatal(err)
			}
			return func() {
				f.exec(t, "UPDATE requests SET open=false,outcome=$2,closed_at=now() WHERE agent_id=$1", other.id, int32(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
			}
		},
		"usageReset": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL,usage_hold_account_id='a',usage_hold_until=$2 WHERE id=$1", other.id, f.now.Add(1000*time.Hour))
			return func() {
				f.exec(t, "UPDATE agents SET usage_hold_account_id=NULL,usage_hold_until=NULL WHERE id=$1", other.id)
			}
		},
	}
	type scenario struct {
		name string
		run  func(*testing.T, *stallFixture)
	}
	var scenarios []scenario
	for name, hold := range holds {
		scenarios = append(scenarios, scenario{"held/" + name, func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 20*time.Minute)
			f.want(t, 0, 0, "Before the time of the leads passed")
			release := hold(t, f)
			for at := 21 * time.Minute; at < 5*time.Hour; at += 10 * time.Minute {
				f.sweep(t, at)
			}
			f.want(t, 0, 0, "While the project moves or asks")
			release()
			f.quiet(t, 5*time.Hour, 5*time.Hour+31*time.Minute)
			f.want(t, 1, 1, "A true stall after the hold")
		}})
	}
	scenarios = append(scenarios,
		scenario{"time", func(t *testing.T, f *stallFixture) {
			told := time.Duration(-1)
			for at := time.Duration(0); at < 2*time.Hour; at += time.Minute {
				f.sweep(t, at)
				f.idle(t)
				if told < 0 && len(f.wakes(f.lead.id)) > 0 {
					told = at
				}
				if all, _ := f.notices(t); all > 0 {
					if told < 0 || at < told+30*time.Minute {
						t.Fatalf("The owner was told at %v and the project lead at %v", at, told)
					}
					if len(f.wakes(f.team.id)) != 1 || len(f.wakes(f.lead.id)) != 1 {
						t.Fatalf("Wakes before the notice: %v", f.commands.commands)
					}
					return
				}
			}
			t.Fatal("A true stall never reached the owner")
		}},
		scenario{"once", func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 40*time.Minute)
			f.want(t, 1, 1, "A true stall")
			// A lead works for some sweeps and becomes idle again.
			for i := range 4 {
				at := time.Duration(i+1) * time.Hour
				f.work(t, f.team.id)
				f.sweep(t, at)
				f.idle(t)
				f.quiet(t, at+time.Minute, at+40*time.Minute)
				f.want(t, 1, 1, "After a short movement")
			}
			f.exec(t, "UPDATE requests SET open=false,outcome=$2,closed_at=now() WHERE project_id=$1 AND open", f.project, int32(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
			f.quiet(t, 6*time.Hour, 7*time.Hour)
			f.want(t, 1, 0, "After the notice was closed")
			f.exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,outcome) VALUES($1,1,5,$2,false,1)", f.task, f.team.id)
			f.quiet(t, 8*time.Hour, 9*time.Hour)
			f.want(t, 2, 1, "After real progress")
			f.exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,outcome) VALUES($1,2,5,$2,false,1)", f.task, f.team.id)
			f.work(t, f.team.id)
			f.sweep(t, 10*time.Hour)
			f.want(t, 2, 0, "Progress closes the notice")
		}},
		scenario{"paused", func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 40*time.Minute)
			f.exec(t, "UPDATE sprints SET phase_id='paused' WHERE id=$1", f.sprint)
			f.quiet(t, time.Hour, 2*time.Hour)
			f.want(t, 1, 0, "A pause withdraws the notice")
			f.exec(t, "UPDATE sprints SET phase_id='build' WHERE id=$1", f.sprint)
			f.quiet(t, 3*time.Hour, 4*time.Hour)
			f.want(t, 2, 1, "A stall after the pause ended")
		}},
		scenario{"single", func(t *testing.T, f *stallFixture) {
			other, sprint := f.agent(t, f.lead.id, levelAsk), newID(t)
			f.exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", other.id)
			f.idle(t)
			f.addSprint(t, sprint, 2, other.id)
			f.addTask(t, newID(t), sprint)
			f.quiet(t, 0, 3*time.Hour)
			f.want(t, 1, 1, "Two stalls of one project")
			var first string
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT work_key FROM work_recoveries WHERE request_id IS NOT NULL").Scan(&first)
			})
			_, first, _ = strings.Cut(first, "/")
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", first)
			f.quiet(t, 4*time.Hour, 5*time.Hour)
			f.want(t, 2, 1, "The second stall outlived the first")
		}},
		scenario{"finishedTasks", func(t *testing.T, f *stallFixture) {
			f.exec(t, "UPDATE tasks SET state='done' WHERE id=$1", f.task)
			for i := range 4 {
				at := time.Duration(i) * 20 * time.Minute
				f.quiet(t, at, at+18*time.Minute)
				f.work(t, f.team.id)
				f.sweep(t, at+19*time.Minute)
				f.idle(t)
			}
			f.want(t, 0, 0, "Before a quiet half hour")
			f.quiet(t, 2*time.Hour, 3*time.Hour)
			if len(f.wakes(f.team.id)) != 0 || len(f.wakes(f.lead.id)) != 1 {
				t.Fatalf("Wakes for a sprint that waits for its lead: %v", f.commands.commands)
			}
			f.want(t, 1, 1, "A finished sprint that nobody takes up")
		}},
		scenario{"importLeft", func(t *testing.T, f *stallFixture) {
			f.importing(t)
			// No other recovery looks at a sprint in its inventory.
			f.exec(t, "DELETE FROM tasks WHERE id=$1", f.task)
			f.exec(t, "UPDATE sprints SET phase_id='inventory' WHERE id=$1", f.sprint)
			for i := range 5 {
				at := time.Duration(i) * 20 * time.Minute
				f.quiet(t, at, at+18*time.Minute)
				f.work(t, f.lead.id)
				f.sweep(t, at+19*time.Minute)
				f.idle(t)
			}
			wakes := f.wakes(f.lead.id)
			if len(wakes) != 3 || !strings.Contains(wakes[0], f.sprint) || !strings.Contains(wakes[0], "inventory") {
				t.Fatalf("The lead was not told what is left within the budget: %q", wakes)
			}
			f.quiet(t, 2*time.Hour, 3*time.Hour)
			f.want(t, 1, 1, "An import that no wake moves")
		}},
		scenario{"importFinish", func(t *testing.T, f *stallFixture) {
			f.importing(t)
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", f.sprint)
			f.quiet(t, 0, 10*time.Minute)
			if wakes := f.wakes(f.lead.id); len(wakes) != 1 || !strings.Contains(wakes[0], "move_project") {
				t.Fatalf("The lead of a verified import was not told to deliver it: %q", wakes)
			}
			f.quiet(t, 11*time.Minute, time.Hour)
			f.want(t, 1, 1, "A verified import that nobody delivers")
		}},
	)
	for _, state := range []string{"paused", "delivered", "draft", "ended", "question", "heldReview"} {
		scenarios = append(scenarios, scenario{"importWaits/" + state, func(t *testing.T, f *stallFixture) {
			f.importing(t)
			f.exec(t, "DELETE FROM tasks WHERE id=$1", f.task)
			f.exec(t, "UPDATE sprints SET phase_id='inventory' WHERE id=$1", f.sprint)
			switch state {
			case "paused":
				f.exec(t, "UPDATE sprints SET phase_id='paused' WHERE id=$1", f.sprint)
			case "delivered":
				f.exec(t, "UPDATE project_stages SET phase_id='delivery' WHERE project_id=$1", f.project)
			case "draft":
				f.exec(t, "UPDATE project_stages SET end_result_agreed=false WHERE project_id=$1", f.project)
			case "ended":
				f.exec(t, "UPDATE projects SET import_end_requested=true WHERE id=$1", f.project)
			case "question":
				if _, err := f.askOwner(t, f.lead, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
					t.Fatal(err)
				}
			case "heldReview":
				f.exec(t, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'verify','Independent review paused. Check the input.',false)", f.sprint)
			}
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 0, 0, "An import that waits for a person")
			if f.commands.count() != 0 {
				t.Fatalf("Studio woke an agent: %v", f.commands.commands)
			}
		}})
	}
	for _, backend := range filingDatabases {
		for _, sc := range scenarios {
			t.Run(backend+"/"+sc.name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				t.Cleanup(func() { <-slots })
				sc.run(t, newStallFixture(t, backend))
			})
		}
	}
}
