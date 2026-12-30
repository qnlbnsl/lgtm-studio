package requests

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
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
	pending      []string // agents that wait for the result of a run
	drawings     []string // agents that wait for a queued list of drawings
	crashes      uint32   // how often a crashed program starts again
	hung         []string // agents whose turn does not end
	writing      []string // agents that write output all the time
	told         map[string]bool
	starts       []string // what the Teams part was asked to start
	startWaits   string
	startRefused error
	signedOut    string // why no sign-in of an agent works
	wakeRefused  error  // why no message reaches a lead
	folderOf     string // the agent that keeps its folder
}

func newStallFixture(t *testing.T, backend string) *stallFixture {
	t.Helper()
	return newStallFixtureOn(t, filingStore(t, backend))
}

func newStallFixtureOn(t *testing.T, db *store.Store) *stallFixture {
	t.Helper()
	f := &stallFixture{fixture: fixtureOnStore(t, db, nil), sprint: newID(t), task: newID(t), now: time.Now(), told: map[string]bool{}}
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

// move lets an agent work and write for one sweep.
func (f *stallFixture) move(t *testing.T, id string, at time.Duration) {
	t.Helper()
	f.work(t, id)
	f.exec(t, "UPDATE agents SET last_output_at=$2 WHERE id=$1", id, f.now.Add(at))
	f.sweep(t, at)
	f.idle(t)
}

func (f *stallFixture) idle(t *testing.T) {
	t.Helper()
	f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE project_id=$1 AND state='working' AND NOT id=ANY($2)", f.project, append([]string{}, f.hung...))
}

// sweep runs one sweep in a new service, as after a restart of the server.
func (f *stallFixture) sweep(t *testing.T, at time.Duration) {
	t.Helper()
	for _, id := range f.writing {
		f.exec(t, "UPDATE agents SET last_output_at=$2 WHERE id=$1", id, f.now.Add(at))
	}
	if err := f.part(t).Sweep(t.Context(), f.now.Add(at)); err != nil {
		t.Fatal(err)
	}
	if id := f.stallID(t); id != "" {
		f.told[id] = true
	}
}

// part returns a new Agents part, as after a restart of the server.
func (f *stallFixture) part(t *testing.T) *agents.Service {
	t.Helper()
	b := board.New(f.db, f.registry, nil)
	s := agents.NewService(f.db, nil, f.registry, filingCommands{f.commands}, projects.NewService(f.db, nil, f.registry, nil, nil, t.Context()), nil, t.Context())
	s.WorkerBoard = b
	s.SetStallHooks(agents.StallHooks{Watch: func(context.Context, machines.Querier) (*webv1.StallWatch, error) {
		return &webv1.StallWatch{On: true, WorkerMinutes: 10, LeadMinutes: 20, CrashRestarts: f.crashes}, nil
	}, PendingRuns: []agents.RunPending{testruns.RunPending, actions.RunPending, func(_ context.Context, _ *store.Tx, ids, _ []string) (bool, error) {
		return slices.ContainsFunc(f.pending, func(id string) bool { return slices.Contains(ids, id) }), nil
	}}})
	s.DrawingsPending = func(_ context.Context, _ *store.Tx, ids []string) (bool, error) {
		return slices.ContainsFunc(f.drawings, func(id string) bool { return slices.Contains(ids, id) }), nil
	}
	if f.signedOut != "" {
		s.SetSignIns(agents.SignInHooks{StartStanding: func(_ context.Context, _ machines.Querier, _, harness, id string) (agents.StartStanding, error) {
			return agents.StartStanding{SignInID: id, Harness: harness, Refused: f.signedOut}, nil
		}})
	}
	b.SetWake(s.WakeAgent)
	if f.wakeRefused != nil {
		b.SetWake(func(context.Context, *store.Tx, string, string, string, string, string) (bool, error) {
			return false, f.wakeRefused
		})
	}
	s.RegisterRequestHooks(agents.RequestHooks{Supervised: true, AutomaticRefusal: f.service.AutomaticRefusal, Waits: f.service.Waits})
	s.StartForLead = func(_ context.Context, _ *store.Tx, _, lead string, request *linkv1.StartWorkerRequest) (string, error) {
		f.starts = append(f.starts, lead+" "+request.Role.String()+" "+request.GetTaskId()+request.GetReviewedSubjectId())
		return f.startWaits, f.startRefused
	}
	return s
}

// act carries out an action for the only work on the notice.
func (f *stallFixture) act(t *testing.T, action webv1.StalledWorkAction, key string) (*webv1.ActOnStalledWorkResponse, error) {
	t.Helper()
	return f.actOn(t, f.shown(t, action), key)
}

// shown is the action of a person who sees the notice now.
func (f *stallFixture) shown(t *testing.T, action webv1.StalledWorkAction) *webv1.ActOnStalledWorkRequest {
	t.Helper()
	request := &webv1.ActOnStalledWorkRequest{ProjectId: f.project, StallId: f.stallID(t), WorkId: f.stalled(t)[0], Action: action}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT revision FROM stalled_work WHERE project_id=$1 AND work_key=$2", f.project, request.WorkId).Scan(&request.Revision)
	})
	return request
}

func (f *stallFixture) actOn(t *testing.T, request *webv1.ActOnStalledWorkRequest, key string) (*webv1.ActOnStalledWorkResponse, error) {
	t.Helper()
	return f.part(t).ActOnStall(t.Context(), store.Request{Key: key, Caller: "owner", Procedure: "ActOnStalledWork", ReceiptSafe: true, FingerprintVersion: 1,
		Fingerprints: map[int16][]byte{1: []byte(request.WorkId)}}, request)
}

// wantState checks the cause and the action of the only work on the notice, and the agents of both.
func (f *stallFixture) wantState(t *testing.T, why string, cause webv1.StalledWorkCause, action webv1.StalledWorkAction, agent, by string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var c webv1.StalledWorkCause
		var a webv1.StalledWorkAction
		var about, does string
		if err := tx.QueryRow(ctx, "SELECT cause,action,coalesce(agent_id,''),coalesce(action_agent_id,'') FROM stalled_work WHERE project_id=$1", f.project).Scan(&c, &a, &about, &does); err != nil {
			return err
		}
		if c != cause || a != action || about != agent || does != by {
			t.Fatalf("%s: the work has the cause %s of %q and the action %s of %q, want %s of %q and %s of %q", why, c, about, a, does, cause, agent, action, by)
		}
		return nil
	})
}

// stallID returns the identifier of the open notice, or an empty text.
func (f *stallFixture) stallID(t *testing.T) (id string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT coalesce((SELECT id FROM project_stalls WHERE project_id=$1),'')", f.project).Scan(&id)
	})
	return id
}

// stalled returns the keys of the work on the open notice.
func (f *stallFixture) stalled(t *testing.T) (keys []string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, "SELECT work_key FROM stalled_work WHERE project_id=$1 ORDER BY work_key", f.project)
		if err != nil {
			return err
		}
		keys, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return keys
}

func (f *stallFixture) wantStalled(t *testing.T, why string, keys ...string) {
	t.Helper()
	slices.Sort(keys)
	if got := f.stalled(t); !slices.Equal(got, keys) {
		t.Fatalf("%s: the notice lists %v, want %v", why, got, keys)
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

// repeat sweeps until the time to. The lead answers each reminder with one turn that calls
// again and then ends.
func (f *stallFixture) repeat(t *testing.T, from, to time.Duration, again func(n int, at time.Time)) {
	t.Helper()
	seen := f.commands.count()
	for at := from; at <= to; at += 5 * time.Minute {
		f.sweep(t, at)
		if n := f.commands.count(); n > seen {
			seen = n
			f.exec(t, "UPDATE agents SET last_output_at=$2 WHERE id=$1", f.lead.id, f.now.Add(at))
			again(n, f.now.Add(at))
		}
		f.idle(t)
	}
}

// verifying puts the sprint of an import into a verification that stalled for a reason.
func (f *stallFixture) verifying(t *testing.T, reason string) {
	t.Helper()
	f.importing(t)
	f.exec(t, "UPDATE tasks SET state='done' WHERE id=$1", f.task)
	f.exec(t, "UPDATE sprints SET phase_id='verify' WHERE id=$1", f.sprint)
	f.output(t, "collect", "Evidence.", f.now)
	f.output(t, "verify", board.IncompleteReview+"Verification stalled. "+reason, f.now)
}

func (f *stallFixture) output(t *testing.T, phase, text string, at time.Time) {
	t.Helper()
	f.exec(t, `INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner,at)
 SELECT $1,coalesce(max(number),0)+1,$2,$3,false,$4 FROM sprint_outputs WHERE sprint_id=$1`, f.sprint, phase, text, at)
}

// toolCall leaves a tool call of the active turn open.
func (f *stallFixture) toolCall(t *testing.T, id string, began time.Duration) {
	t.Helper()
	f.exec(t, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,tool_title,tool_status,tool_revision) VALUES($1,2,1,$2,2,'tools','Run the tests',2,1)", id, f.now.Add(began))
}

// hang starts an agent whose turn gives no output and does not end.
func (f *stallFixture) hang(t *testing.T, id string) {
	t.Helper()
	f.work(t, id)
	f.hung = append(f.hung, id)
}

// defining turns the project into an import whose discovery is settled and whose lead
// still has to write the definition.
func (f *stallFixture) defining(t *testing.T) {
	t.Helper()
	f.importing(t)
	f.exec(t, "UPDATE project_stages SET phase_id='define',end_result_agreed=false WHERE project_id=$1", f.project)
	f.exec(t, "UPDATE projects SET import_start_commit='abc' WHERE id=$1", f.project)
	f.exec(t, "INSERT INTO import_discovery(project_id,part,state) VALUES($1,'architecture','mapped'),($1,'products','reported')", f.project)
	f.exec(t, "DELETE FROM tasks WHERE id=$1", f.task)
	f.exec(t, "DELETE FROM teams WHERE id=$1", f.team.id)
	f.exec(t, "DELETE FROM sprints WHERE id=$1", f.sprint)
}

// text returns the text of the only work on the open notice.
func (f *stallFixture) text(t *testing.T) (text string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT trim(CASE WHEN cause=1 THEN way||' '||body ELSE body||' '||way END) FROM stalled_work WHERE project_id=$1", f.project).Scan(&text)
	})
	return text
}

// notices counts the stall notices that the owner ever got, and those that are open. No notice is a question.
func (f *stallFixture) notices(t *testing.T) (all, open int) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var asked bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM project_stalls WHERE project_id=$1) <> EXISTS(SELECT 1 FROM stalled_work WHERE project_id=$1)", f.project).Scan(&asked); err != nil {
			return err
		}
		if asked {
			t.Error("A notice without work, or work without a notice.")
		}
		rows, err := tx.Query(ctx, "SELECT body FROM requests WHERE project_id=$1 AND by_tool", f.project)
		if err != nil {
			return err
		}
		bodies, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
		if err != nil {
			return err
		}
		for _, body := range bodies {
			q := new(linkv1.QuestionAsked)
			if err := proto.Unmarshal(body, q); err != nil {
				return err
			}
			if text := q.Questions[0].Text; strings.Contains(text, " is stalled. ") || strings.Contains(text, " has written nothing for ") {
				t.Errorf("A stall became a question: %q", text)
			}
		}
		return nil
	})
	if f.stallID(t) != "" {
		open = 1
	}
	return len(f.told), open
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

type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (*queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// The work that waits for the owner's notice shares one look at its project.
func TestStallSweepCost(t *testing.T) {
	config := migrated.NewDatabase(t, "stallcost", filingParts()...)
	var queries queryCounter
	config.ConnConfig.Tracer = &queries
	db, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	f := newStallFixtureOn(t, db)
	const claims = 198
	for i := range claims {
		w := f.agent(t, f.team.id, levelAsk)
		f.exec(t, "UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", w.id)
		f.exec(t, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,holder_agent_id,added_by_owner,last_event_number)
 VALUES($1,$2,$3,$4,'Write part','Write it.',1,$6,$6,'',1,'claimed',$5,false,0)`, newID(t), f.project, f.sprint, i+2, w.id, []string{})
	}
	f.sweep(t, 0)
	// The leads heard of every claim.
	f.exec(t, "UPDATE work_recoveries SET step=3,due_at=$1", f.now.Add(10*time.Minute))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var n int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM work_recoveries WHERE step=3 AND work_key LIKE 'task/%'").Scan(&n)
		if err == nil && n != claims {
			t.Fatalf("%d of %d claims wait for the owner's notice", n, claims)
		}
		return err
	})
	other := f.agent(t, f.lead.id, levelAsk)
	f.writing = []string{other.id}
	for i, hold := range []string{"while the project moves", "while the project is quiet"} {
		f.sweep(t, time.Duration(11+2*i)*time.Minute)
		before := queries.n.Load()
		f.sweep(t, time.Duration(12+2*i)*time.Minute)
		if n := queries.n.Load() - before; n > claims {
			t.Errorf("One sweep %s took %d queries for %d stalled claims", hold, n, claims)
		} else {
			t.Logf("One sweep %s took %d queries", hold, n)
		}
		f.writing = nil
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id)
	}
	f.quiet(t, 15*time.Minute, 50*time.Minute)
	f.want(t, 1, 1, "Many stalls of one project")
}

func TestStallNotice(t *testing.T) {
	slots := make(chan struct{}, 8)
	// Each hold keeps the project moving, or leaves it with a question, until the returned function ends it.
	holds := map[string]func(*testing.T, *stallFixture) func(){
		"working": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.writing = []string{other.id}
			return func() {
				f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", other.id)
				f.writing = nil
			}
		},
		"toolCall": func(t *testing.T, f *stallFixture) func() {
			other := f.agent(t, f.lead.id, levelAsk)
			f.toolCall(t, other.id, 90*time.Minute)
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
				f.move(t, f.team.id, at)
				f.quiet(t, at+time.Minute, at+40*time.Minute)
				f.want(t, 1, 1, "After a short movement")
			}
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
			f.wantStalled(t, "Two stalls of one project", "lead/"+f.sprint, "lead/"+sprint)
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", sprint)
			f.quiet(t, 4*time.Hour, 5*time.Hour)
			f.want(t, 1, 1, "The second stall outlived the first")
			f.wantStalled(t, "The second stall outlived the first", "lead/"+f.sprint)
		}},
		scenario{"finishedTasks", func(t *testing.T, f *stallFixture) {
			f.exec(t, "UPDATE tasks SET state='done' WHERE id=$1", f.task)
			for i := range 4 {
				at := time.Duration(i) * 20 * time.Minute
				f.quiet(t, at, at+18*time.Minute)
				f.move(t, f.team.id, at+19*time.Minute)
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
			f.exec(t, "INSERT INTO end_result_statements(project_id,number,text,exclusion,revision) VALUES($1,1,'Repository records: the guides and the settings',false,1)", f.project)
			for i := range 5 {
				at := time.Duration(i) * 20 * time.Minute
				f.quiet(t, at, at+18*time.Minute)
				f.move(t, f.lead.id, at+19*time.Minute)
			}
			wakes := f.wakes(f.lead.id)
			if len(wakes) != 3 || !strings.Contains(wakes[0], "- Deliverable 1. Repository records is in inventory (sprint_id "+f.sprint+").") {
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
	scenarios = append(scenarios,
		scenario{"hungWorker", func(t *testing.T, f *stallFixture) {
			other := f.agent(t, f.lead.id, levelAsk)
			f.hang(t, other.id)
			f.quiet(t, 0, 40*time.Minute)
			f.want(t, 0, 0, "Before the time of the leads passed")
			f.quiet(t, 41*time.Minute, time.Hour)
			f.want(t, 1, 1, "A stall beside a worker that hangs")
		}},
		scenario{"hungWorkerWrites", func(t *testing.T, f *stallFixture) {
			other := f.agent(t, f.lead.id, levelAsk)
			f.hang(t, other.id)
			f.quiet(t, 0, 15*time.Minute)
			f.writing = []string{other.id}
			f.quiet(t, 16*time.Minute, 2*time.Hour)
			f.want(t, 0, 0, "After fresh output")
			f.writing = nil
			f.quiet(t, 2*time.Hour, 2*time.Hour+29*time.Minute)
			f.want(t, 0, 0, "Half an hour after the last output")
			f.quiet(t, 2*time.Hour+30*time.Minute, 3*time.Hour+5*time.Minute)
			f.want(t, 1, 1, "The same turn hangs again")
		}},
		scenario{"hungToolCall", func(t *testing.T, f *stallFixture) {
			other := f.agent(t, f.lead.id, levelAsk)
			f.hang(t, other.id)
			f.toolCall(t, other.id, 0)
			f.quiet(t, 0, 4*time.Hour)
			f.want(t, 0, 0, "While the call can still run")
			f.quiet(t, 4*time.Hour+time.Minute, 5*time.Hour)
			f.want(t, 1, 1, "A call that never ends")
		}},
		scenario{"betweenSweeps", func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 32*time.Minute)
			// A whole turn ran after this sweep and before the next one.
			f.exec(t, "UPDATE agents SET last_output_at=$2 WHERE id=$1", f.team.id, f.now.Add(32*time.Minute+30*time.Second))
			f.quiet(t, 33*time.Minute, time.Hour+2*time.Minute)
			f.want(t, 0, 0, "Less than half an hour after output")
			f.quiet(t, time.Hour+3*time.Minute, time.Hour+4*time.Minute)
			f.want(t, 1, 1, "Half an hour after output")
		}},
		scenario{"hungLead", func(t *testing.T, f *stallFixture) {
			f.hang(t, f.lead.id)
			f.quiet(t, 0, 30*time.Minute)
			f.want(t, 0, 0, "Before the time of the leads passed")
			f.quiet(t, 31*time.Minute, 90*time.Minute)
			f.want(t, 1, 1, "A stall that a hung project lead cannot solve")
			if len(f.wakes(f.lead.id)) != 0 || !strings.Contains(f.text(t), "found the project lead unavailable") {
				t.Fatalf("Notice: %q, wakes: %v", f.text(t), f.commands.commands)
			}
		}},
		scenario{"importHungLead", func(t *testing.T, f *stallFixture) {
			f.importing(t)
			f.exec(t, "DELETE FROM tasks WHERE id=$1", f.task)
			f.exec(t, "UPDATE sprints SET phase_id='inventory' WHERE id=$1", f.sprint)
			f.hang(t, f.lead.id)
			f.quiet(t, 0, 49*time.Minute)
			f.want(t, 0, 0, "Before the silence and the half hour passed")
			f.quiet(t, 50*time.Minute, 5*time.Hour)
			f.want(t, 1, 1, "An import whose lead hangs")
			if !strings.Contains(f.text(t), " has written nothing for 5") || f.commands.count() != 0 {
				t.Fatalf("Notice: %q, wakes: %v", f.text(t), f.commands.commands)
			}
		}},
		scenario{"stalledVerification", func(t *testing.T, f *stallFixture) {
			f.verifying(t, "The page did not load.")
			f.quiet(t, 0, 25*time.Minute)
			f.want(t, 0, 0, "Before the time of the leads passed")
			f.move(t, f.lead.id, 26*time.Minute)
			f.quiet(t, 27*time.Minute, 3*time.Hour)
			if len(f.wakes(f.lead.id)) != 1 || len(f.wakes(f.team.id)) != 0 {
				t.Fatalf("Wakes for a stalled verification: %v", f.commands.commands)
			}
			if text := f.wakes(f.lead.id)[0]; !strings.Contains(text, "The page did not load.") || !strings.Contains(text, "Resolve the verification issue before retrying.") {
				t.Fatalf("The reminder does not say what to resolve: %q", text)
			}
			f.want(t, 1, 1, "A stalled verification that the lead ignores")
		}},
		scenario{"define", func(t *testing.T, f *stallFixture) {
			f.defining(t)
			f.quiet(t, 0, 25*time.Minute)
			f.want(t, 0, 0, "Before the time of the lead passed")
			f.move(t, f.lead.id, 26*time.Minute)
			f.quiet(t, 27*time.Minute, 3*time.Hour)
			if wakes := f.wakes(f.lead.id); len(wakes) != 1 || !strings.Contains(wakes[0], "complete the definition") {
				t.Fatalf("Reminders in Define: %q", wakes)
			}
			f.want(t, 1, 1, "A definition that its lead left")
		}},
	)
	// A lead that repeats itself for two days hears of it three times at most, and the owner once.
	const days = 48 * time.Hour
	repeats := func(name string, least int, start func(*testing.T, *stallFixture), again func(*testing.T, *stallFixture, int, time.Time)) {
		scenarios = append(scenarios, scenario{"repeats/" + name, func(t *testing.T, f *stallFixture) {
			start(t, f)
			f.repeat(t, 0, days, func(n int, at time.Time) { again(t, f, n, at) })
			if lead, team := len(f.wakes(f.lead.id)), len(f.wakes(f.team.id)); max(lead, team) < least || max(lead, team) > 3 {
				t.Errorf("The project lead got %d reminders and the team lead %d", lead, team)
			}
			f.want(t, 1, 1, "A lead that repeats itself")
		}})
	}
	repeats("verification", 1, func(t *testing.T, f *stallFixture) { f.verifying(t, "The decoder is missing.") },
		func(t *testing.T, f *stallFixture, _ int, at time.Time) {
			f.output(t, "verify", board.IncompleteReview+"Verification stalled. The decoder is missing.", at)
		})
	repeats("otherFailures", 2, func(t *testing.T, f *stallFixture) { f.verifying(t, "Failure 0.") },
		func(t *testing.T, f *stallFixture, n int, at time.Time) {
			f.output(t, "verify", fmt.Sprintf("%sVerification stalled. Failure %d.", board.IncompleteReview, n), at)
		})
	repeats("define", 1, func(t *testing.T, f *stallFixture) { f.defining(t) }, func(t *testing.T, f *stallFixture, _ int, _ time.Time) {
		f.exec(t, "UPDATE project_stages SET end_result_revision=end_result_revision+1 WHERE project_id=$1", f.project)
	})
	repeats("importPhases", 1, func(t *testing.T, f *stallFixture) {
		f.importing(t)
		f.exec(t, "DELETE FROM tasks WHERE id=$1", f.task)
		f.exec(t, "UPDATE sprints SET phase_id='inventory' WHERE id=$1", f.sprint)
	}, func(t *testing.T, f *stallFixture, _ int, at time.Time) {
		f.output(t, "inventory", "The same inventory.", at)
	})
	repeats("sprintPhases", 1, func(*testing.T, *stallFixture) {},
		func(t *testing.T, f *stallFixture, _ int, at time.Time) { f.output(t, "build", "The same step.", at) })
	repeats("rejectedTask", 1, func(t *testing.T, f *stallFixture) {
		w := f.agent(t, f.team.id, levelAsk)
		f.exec(t, "UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", w.id)
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$2 WHERE id=$1", f.task, w.id)
	}, func(t *testing.T, f *stallFixture, _ int, at time.Time) {
		f.exec(t, `INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,outcome,at)
 SELECT $1,coalesce(max(number),0)+1,8,$2,false,2,$3 FROM task_events WHERE task_id=$1`, f.task, f.team.id, at)
	})
	scenarios = append(scenarios,
		scenario{"defineOwnerActs", func(t *testing.T, f *stallFixture) {
			f.defining(t)
			again := func(int, time.Time) {
				f.exec(t, "UPDATE project_stages SET end_result_revision=end_result_revision+1 WHERE project_id=$1", f.project)
			}
			f.repeat(t, 0, 2*time.Hour, again)
			f.want(t, 1, 1, "A definition that its lead left")
			// The lead works for a moment without a result.
			f.move(t, f.lead.id, 2*time.Hour+time.Minute)
			f.repeat(t, 2*time.Hour+2*time.Minute, 4*time.Hour, again)
			f.want(t, 1, 1, "After a short movement in Define")
			f.exec(t, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text,origin) VALUES($1,900,1,$2,900,'user','Go on.','owner')", f.lead.id, f.now.Add(4*time.Hour))
			f.repeat(t, 4*time.Hour+time.Minute, 7*time.Hour, again)
			if n := len(f.wakes(f.lead.id)); n != 2 {
				t.Errorf("The lead got %d reminders, want one before and one after the owner's message", n)
			}
			f.want(t, 2, 1, "A second stall after the owner's message")
		}},
		scenario{"mapScan", func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 20*time.Minute)
			f.exec(t, `INSERT INTO architecture_jobs(id,repository_id,state,stage,folder_id,machine_id,checkout_path,use_agent,refresh,started_at,updated_at)
 SELECT 'scan',repository_id,1,1,'','','',false,true,$2,$2 FROM projects WHERE id=$1`, f.project, f.now.Add(20*time.Minute))
			f.quiet(t, 21*time.Minute, 2*time.Hour)
			f.want(t, 0, 0, "While the map is scanned")
			f.exec(t, "UPDATE architecture_jobs SET state=2,finished_at=$1", f.now.Add(2*time.Hour+30*time.Second))
			f.quiet(t, 2*time.Hour+time.Minute, 2*time.Hour+30*time.Minute)
			f.want(t, 0, 0, "Less than half an hour after the scan")
			f.quiet(t, 2*time.Hour+31*time.Minute, 2*time.Hour+32*time.Minute)
			f.want(t, 1, 1, "Half an hour after the scan")
		}},
	)
	for _, state := range []string{"question", "answeredProducts", "finalDraft", "map", "mapErrored"} {
		scenarios = append(scenarios, scenario{"defineWaits/" + state, func(t *testing.T, f *stallFixture) {
			f.defining(t)
			switch state {
			case "question":
				if _, err := f.askOwner(t, f.lead, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
					t.Fatal(err)
				}
			case "answeredProducts":
				f.exec(t, "UPDATE import_discovery SET single_product=true WHERE project_id=$1 AND part='products'", f.project)
			case "finalDraft":
				f.exec(t, "UPDATE projects SET import_scope_ready=true,import_extras='{}' WHERE id=$1", f.project)
			case "map":
				f.exec(t, "UPDATE import_discovery SET state='working' WHERE project_id=$1 AND part='architecture'", f.project)
			case "mapErrored":
				f.exec(t, "UPDATE import_discovery SET state='errored' WHERE project_id=$1 AND part='architecture'", f.project)
			}
			f.quiet(t, 0, 2*time.Hour)
			f.want(t, 0, 0, "A definition that waits for its owner or the map")
			if f.commands.count() != 0 {
				t.Fatalf("Studio woke an agent: %v", f.commands.commands)
			}
		}})
	}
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
	// addTeam adds a sprint whose team is idle and whose task nobody took.
	addTeam := func(t *testing.T, f *stallFixture, number int) (testAgent, string) {
		team, sprint := f.agent(t, f.lead.id, levelAsk), newID(t)
		f.exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", team.id)
		f.idle(t)
		f.addSprint(t, sprint, number, team.id)
		f.addTask(t, newID(t), sprint)
		return team, sprint
	}
	wait := func(t *testing.T, f *stallFixture, by string, req *linkv1.WaitForWorkRequest) (err error) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err = board.New(f.db, f.registry, nil).WaitForWork(ctx, tx, by, req)
			return nil
		})
		return err
	}
	scenarios = append(scenarios,
		scenario{"five", func(t *testing.T, f *stallFixture) {
			keys := []string{"lead/" + f.sprint}
			for number := 2; number <= 5; number++ {
				_, sprint := addTeam(t, f, number)
				keys = append(keys, "lead/"+sprint)
			}
			f.quiet(t, 0, 3*time.Hour)
			f.want(t, 1, 1, "Five stalls of one project")
			f.wantStalled(t, "Five stalls of one project", keys...)
			// A question of the lead stands beside the notice.
			if _, err := f.askOwner(t, f.lead, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
				t.Fatal(err)
			}
			f.quiet(t, 3*time.Hour, 4*time.Hour)
			f.want(t, 1, 1, "Beside a question")
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var open int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM requests WHERE project_id=$1 AND open", f.project).Scan(&open); err != nil || open != 1 {
					t.Errorf("%d open questions beside the notice: %v", open, err)
				}
				return nil
			})
		}},
		scenario{"onPurpose", func(t *testing.T, f *stallFixture) {
			team, sprint := addTeam(t, f, 2)
			if err := wait(t, f, team.id, &linkv1.WaitForWorkRequest{SprintId: &f.sprint, Reason: "No.", ForSprintId: &sprint}); err == nil {
				t.Fatal("A team lead recorded a wait of another team")
			}
			request := &linkv1.WaitForWorkRequest{SprintId: &sprint, Reason: "It needs the parser.", ForSprintId: &f.sprint}
			if err := wait(t, f, team.id, request); err != nil {
				t.Fatal(err)
			}
			if err := wait(t, f, f.team.id, &linkv1.WaitForWorkRequest{TaskId: &f.task, Reason: "No.", ForSprintId: &sprint}); err == nil {
				t.Fatal("Two waits closed a circle")
			}
			f.work(t, f.team.id)
			f.writing = []string{f.team.id}
			for at := time.Duration(0); at < 5*time.Hour; at += 10 * time.Minute {
				f.sweep(t, at)
			}
			f.want(t, 0, 0, "While the awaited work moves")
			if f.commands.count() != 0 {
				t.Fatalf("Studio woke an agent for work that waits: %v", f.commands.commands)
			}
			f.writing = nil
			f.idle(t)
			f.quiet(t, 5*time.Hour, 7*time.Hour)
			f.want(t, 1, 1, "The awaited work stalls")
			f.wantStalled(t, "Only the awaited work is named", "lead/"+f.sprint)
			if len(f.wakes(team.id)) != 0 {
				t.Fatalf("The waiting team was woken: %v", f.wakes(team.id))
			}
			f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", f.sprint)
			f.sweep(t, 7*time.Hour+time.Minute)
			if wakes := f.wakes(team.id); len(wakes) != 1 || !strings.Contains(wakes[0], "The wait of Parsing") {
				t.Fatalf("The team did not hear once that its wait ended: %q", wakes)
			}
			f.idle(t)
			f.quiet(t, 7*time.Hour+2*time.Minute, 10*time.Hour)
			f.want(t, 2, 1, "A stall after the wait")
			f.wantStalled(t, "A stall after the wait", "lead/"+sprint)
			// A wait that a lead records later takes its work off the notice, and its end brings the stall back.
			other, awaited := addTeam(t, f, 3)
			f.work(t, other.id)
			f.writing = []string{other.id}
			if err := wait(t, f, f.lead.id, &linkv1.WaitForWorkRequest{SprintId: &sprint, Reason: "It needs the list.", ForSprintId: &awaited}); err != nil {
				t.Fatal(err)
			}
			f.sweep(t, 11*time.Hour)
			f.want(t, 2, 0, "A wait on reported work")
			if err := wait(t, f, f.lead.id, &linkv1.WaitForWorkRequest{SprintId: &sprint, End: true}); err != nil {
				t.Fatal(err)
			}
			f.writing = nil
			f.idle(t)
			f.quiet(t, 11*time.Hour, 13*time.Hour)
			f.want(t, 3, 1, "After the end of the wait")
			f.wantStalled(t, "After the end of the wait", "lead/"+sprint, "lead/"+awaited)
		}},
		scenario{"pausedProject", func(t *testing.T, f *stallFixture) {
			f.exec(t, "INSERT INTO project_pauses(project_id,paused_at) VALUES($1,$2)", f.project, f.now)
			f.quiet(t, 0, 3*time.Hour)
			f.want(t, 0, 0, "A paused project")
			if f.commands.count() != 0 {
				t.Fatalf("Studio woke a paused project: %v", f.commands.commands)
			}
			f.exec(t, "DELETE FROM project_pauses")
			f.quiet(t, 3*time.Hour, 4*time.Hour)
			f.want(t, 1, 1, "After the pause")
		}},
		scenario{"reviewBrowser", func(t *testing.T, f *stallFixture) {
			f.verifying(t, "The browser is away.")
			f.exec(t, "INSERT INTO import_browser_waits(sprint_id,submission,attempts,waiting) VALUES($1,1,1,1)", f.sprint)
			f.quiet(t, 0, 29*time.Minute)
			f.want(t, 0, 0, "Less than half an hour")
			f.quiet(t, 30*time.Minute, 3*time.Hour)
			f.want(t, 1, 1, "The review browser stays away")
			f.wantStalled(t, "The review browser stays away", "browser/"+f.sprint)
			f.exec(t, "UPDATE import_browser_waits SET waiting=0")
			f.sweep(t, 3*time.Hour+time.Minute)
			f.want(t, 1, 0, "The review browser is back")
		}},
		scenario{"runnerAway", func(t *testing.T, f *stallFixture) {
			w := f.agent(t, f.team.id, levelAsk)
			f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$2 WHERE id=$1", f.task, w.id)
			f.hung = []string{w.id}
			f.commands.setHeld(f.machine, false)
			f.quiet(t, 0, 29*time.Minute)
			f.want(t, 0, 0, "Less than half an hour")
			f.quiet(t, 30*time.Minute, 3*time.Hour)
			f.want(t, 1, 1, "A runner stays away")
			f.wantStalled(t, "A runner stays away", "machine/"+f.project+"/"+f.machine)
			f.commands.setHeld(f.machine, true)
			f.sweep(t, 3*time.Hour+time.Minute)
			f.want(t, 1, 0, "The runner is back")
		}},
		scenario{"heldFolder", func(t *testing.T, f *stallFixture) {
			w := f.agent(t, f.team.id, levelAsk)
			f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$2 WHERE id=$1", f.task, w.id)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_not_reported',active_turn=NULL,holds_folder=true WHERE id=$1", w.id)
			f.quiet(t, 0, 29*time.Minute)
			f.want(t, 0, 0, "Less than half an hour")
			f.quiet(t, 30*time.Minute, 3*time.Hour)
			f.want(t, 1, 1, "An errored agent keeps its folder")
			f.wantStalled(t, "An errored agent keeps its folder", "folder/"+w.id)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var holds bool
				if err := tx.QueryRow(ctx, "SELECT holds_folder FROM agents WHERE id=$1", w.id).Scan(&holds); err != nil || !holds {
					t.Errorf("Studio took the folder away: %v", err)
				}
				return nil
			})
		}},
	)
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

const (
	causeNoReviewer = webv1.StalledWorkCause_STALLED_WORK_CAUSE_NO_REVIEWER
	causeStopped    = webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_STOPPED
	causeNoResult   = webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_NO_RESULT
	causeLeadIdle   = webv1.StalledWorkCause_STALLED_WORK_CAUSE_LEAD_IDLE
	causeErrored    = webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_ERRORED
	actNone         = webv1.StalledWorkAction_STALLED_WORK_ACTION_NONE
	actReviewer     = webv1.StalledWorkAction_STALLED_WORK_ACTION_START_REVIEWER
	actAgent        = webv1.StalledWorkAction_STALLED_WORK_ACTION_START_AGENT
	actWake         = webv1.StalledWorkAction_STALLED_WORK_ACTION_WAKE_LEAD
	actResume       = webv1.StalledWorkAction_STALLED_WORK_ACTION_RESUME_AGENT
)

// Each stalled piece of work names its cause and the action that helps, and the action works once.
func TestStalledWorkActions(t *testing.T) {
	refusal := func(t *testing.T, err error, want string) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
			t.Fatalf("the action gave %v, want the refusal %q", err, want)
		}
	}
	done := func(t *testing.T, f *stallFixture, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		f.wantStalled(t, "The person acted")
	}
	// holder gives the task to a worker in a final or idle state.
	holder := func(t *testing.T, f *stallFixture, state string) testAgent {
		t.Helper()
		w := f.agent(t, f.team.id, levelAsk)
		f.exec(t, "UPDATE agents SET state=$2,active_turn=NULL,failure_reason=CASE WHEN $2='failed' THEN 'process_ended' END WHERE id=$1", w.id, state)
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$2 WHERE id=$1", f.task, w.id)
		return w
	}
	for name, run := range map[string]func(*testing.T, *stallFixture){
		"builderNobody": func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "Nobody took the task", causeLeadIdle, actWake, f.team.id, f.team.id)
			before := len(f.wakes(f.team.id))
			_, err := f.act(t, actWake, "one")
			done(t, f, err)
			if texts := f.wakes(f.team.id); len(texts) != before+1 || !strings.Contains(texts[before], "The owner asks you to continue this work.") {
				t.Fatalf("the lead heard %q", texts[before:])
			}
		},
		"reviewer": func(t *testing.T, f *stallFixture) {
			f.exec(t, "UPDATE tasks SET kind=3 WHERE id=$1", f.task)
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "No reviewer", causeNoReviewer, actReviewer, "", "")
			f.startRefused = &agents.WorkerRefusal{Sentence: "No reviewer of another vendor is available."}
			_, err := f.act(t, actReviewer, "one")
			refusal(t, err, "No reviewer of another vendor is available.")
			f.wantStalled(t, "A refused start keeps the notice", "task/"+f.task)
			f.startRefused, f.startWaits = nil, "The machine has no free place."
			request := f.shown(t, actReviewer)
			reply, err := f.actOn(t, request, "two")
			done(t, f, err)
			if reply.GetWaitsBecause() != f.startWaits {
				t.Fatalf("the reply is %v", reply)
			}
			n := len(f.starts)
			if again, err := f.actOn(t, request, "two"); err != nil || again.GetWaitsBecause() != f.startWaits {
				t.Fatalf("the repeated call gave %v and %v", again, err)
			}
			_, err = f.actOn(t, request, "three")
			refusal(t, err, "The work moved in the meantime.")
			if len(f.starts) != n || f.starts[n-1] != f.team.id+" WORKER_ROLE_REVIEWER "+f.task {
				t.Fatalf("the starts are %v", f.starts)
			}
		},
		"stoppedBuilder": func(t *testing.T, f *stallFixture) {
			w := holder(t, f, "stopped")
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "The builder stopped", causeStopped, actAgent, w.id, "")
			_, err := f.act(t, actWake, "one")
			refusal(t, err, "The work moved in the meantime.")
			_, err = f.act(t, actAgent, "two")
			done(t, f, err)
			if len(f.starts) != 1 || f.starts[0] != f.team.id+" WORKER_ROLE_BUILDER "+f.task {
				t.Fatalf("the starts are %v", f.starts)
			}
		},
		"erroredBuilder": func(t *testing.T, f *stallFixture) {
			w := holder(t, f, "failed")
			f.exec(t, "UPDATE agents SET harness='codex' WHERE id=$1", w.id)
			choice, _ := proto.Marshal(&webv1.HarnessChoice{Harness: "codex", Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{SignedIn: true, Levels: []webv1.PermissionLevel{levelAsk}}}})
			f.exec(t, "INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES($1,$2,'codex',true,$3)", newID(t), f.machine, choice)
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "The builder errored", causeErrored, actResume, w.id, w.id)
			_, err := f.act(t, actResume, "one")
			done(t, f, err)
			var state string
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT state FROM agents WHERE id=$1", w.id).Scan(&state)
			})
			if state != "starting" {
				t.Fatalf("the agent is %s", state)
			}
		},
		"idleBuilder": func(t *testing.T, f *stallFixture) {
			w := holder(t, f, "idle")
			f.exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner) VALUES($1,1,3,$2,false)", f.task, w.id)
			for at := time.Duration(0); at <= 2*time.Hour; at += time.Minute {
				f.exec(t, "UPDATE agents SET last_answer_turn=last_turn WHERE id=$1", w.id)
				f.quiet(t, at, at)
			}
			f.wantState(t, "The builder filed nothing", causeNoResult, actWake, w.id, f.team.id)
			// The machine goes away, so nobody can wake the lead.
			f.commands.setHeld(f.machine, false)
			f.sweep(t, 121*time.Minute)
			f.wantState(t, "The machine is away", causeNoResult, actNone, w.id, "")
			f.commands.setHeld(f.machine, true)
			f.sweep(t, 122*time.Minute)
			f.wantState(t, "The machine is back", causeNoResult, actWake, w.id, f.team.id)
			// The builder stops while the notice is open.
			f.exec(t, "UPDATE agents SET state='stopped' WHERE id=$1", w.id)
			_, err := f.act(t, actWake, "one")
			refusal(t, err, "The work moved in the meantime.")
		},
		"deliverable": func(t *testing.T, f *stallFixture) {
			f.verifying(t, "The reviewer gave no verdict.")
			f.quiet(t, 0, 50*time.Minute)
			f.wantState(t, "No reviewer of the deliverable", causeNoReviewer, actReviewer, "", "")
			_, err := f.act(t, actReviewer, "one")
			done(t, f, err)
			if len(f.starts) != 1 || f.starts[0] != f.lead.id+" WORKER_ROLE_REVIEWER "+f.team.id {
				t.Fatalf("the starts are %v", f.starts)
			}
		},
		"paused": func(t *testing.T, f *stallFixture) {
			f.quiet(t, 0, 50*time.Minute)
			request := f.shown(t, actWake)
			f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,'',$2)", f.project, f.now)
			_, err := f.actOn(t, request, "one")
			refusal(t, err, "The work moved in the meantime.")
			request.ProjectId = newID(t)
			if _, err := f.actOn(t, request, "two"); connect.CodeOf(err) != connect.CodeNotFound {
				t.Fatalf("an unknown project gave %v", err)
			}
		},
	} {
		for _, backend := range filingDatabases {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				run(t, newStallFixture(t, backend))
			})
		}
	}
}
