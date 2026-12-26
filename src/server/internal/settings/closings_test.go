package settings

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// The columns of the other parts' tables that the closing reports read.
const (
	closingAgents = `CREATE TABLE agents(id text PRIMARY KEY,project_id text,machine_id text,start_id text,state text,role text,
 last_turn bigint NOT NULL DEFAULT 0,active_turn bigint,chat_retired boolean NOT NULL DEFAULT false,permission_level integer NOT NULL DEFAULT 3,
 name text NOT NULL DEFAULT 'Builder 1',holds_folder boolean NOT NULL DEFAULT false,resume_mark text)`
	closingItems = `CREATE TABLE thread_items(agent_id text,number bigint,turn bigint,kind text,tool_kind integer,began_at timestamptz,turn_opened_at timestamptz)`
)

type closingFixture struct {
	t       *testing.T
	db      *store.Store
	service *Service
	c       *Closings
	// requests holds the request of each agent's newest prompt, as the runner keeps it with the turn.
	requests map[string]string
}

func newClosingFixture(t *testing.T, engine string) *closingFixture {
	t.Helper()
	ctx := t.Context()
	var db *store.Store
	if engine == "SQLite" {
		var err error
		if db, err = store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "closings.db")); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err = db.Migrate(ctx, Migrations(), workflow.Migrations()); err != nil {
			t.Fatal(err)
		}
	} else {
		db = migrated.NewStore(t, "closings", Migrations(), workflow.Migrations())
	}
	f := &closingFixture{t: t, db: db, service: NewService(db, nil, nil, ctx, Options{}), c: &Closings{}, requests: map[string]string{}}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		for _, q := range []string{closingAgents, closingItems,
			"CREATE TABLE projects(id text PRIMARY KEY,repository_id text,kind text,import_request_id text)",
			"CREATE TABLE sprints(id text PRIMARY KEY,number integer)", "INSERT INTO sprints VALUES('sprint',1)",
			"CREATE TABLE tasks(id text PRIMARY KEY,sprint_id text,number integer,title text)", "CREATE TABLE chats(agent_id text PRIMARY KEY,repository_id text)",
			"INSERT INTO projects(id,repository_id,kind) VALUES('project','repo',NULL),('repository','repo','repository'),('import','repo','import')"} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	workflowtest.RoleTexts(t, db)
	return f
}

func (f *closingFixture) write(fn func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), fn); err != nil {
		f.t.Fatal(err)
	}
}

func (f *closingFixture) exec(query string, args ...any) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
}

func (f *closingFixture) agent(id, role string) {
	f.t.Helper()
	project := "project"
	if role == "explorer" {
		project = "import"
	}
	f.agentIn(id, role, project)
}

// agentIn makes an agent that has the place of its role in the shipped workflow of the project.
func (f *closingFixture) agentIn(id, role, project string) {
	f.t.Helper()
	f.exec("INSERT INTO agents(id,project_id,machine_id,start_id,state,role) VALUES($1,$3,'machine','start','idle',$2)", id, role, project)
	workflowtest.Caller(f.t, f.db, id)
}

// work opens a turn of a new assignment, in which a chat runs a command.
func (f *closingFixture) work(id string, turn int) {
	f.t.Helper()
	f.assigned(id)
	f.opened(id, turn)
	f.used(id, turn)
}

func (f *closingFixture) assigned(id string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Assigned(ctx, tx, id, "") })
}

// task gives an agent the task with the number on the board and returns the name of the assignment.
func (f *closingFixture) task(id string, number int) string {
	f.t.Helper()
	task, title := fmt.Sprintf("task-%d", number), fmt.Sprintf("Review part %d", number)
	f.exec("INSERT INTO tasks(id,sprint_id,number,title) VALUES($1,'sprint',$2,$3)", task, number, title)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Assigned(ctx, tx, id, task) })
	return fmt.Sprintf("1.%d %s", number, title)
}

// names checks the assignments that the message of the agent's newest request names.
func (f *closingFixture) names(id string, want ...string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		text, err := f.c.Text(ctx, tx, id, f.requests[id])
		if err != nil {
			return err
		}
		if strings.Contains(text, "recording is on") {
			f.t.Fatalf("The message claims that recording is on: %q", text)
		}
		var got []string
		for _, line := range strings.Split(text, "\n")[1:] {
			got = append(got, strings.TrimPrefix(line, "- "))
		}
		if !slices.Equal(got, want) {
			f.t.Fatalf("The message names %q, want %q.", got, want)
		}
		return nil
	})
}

func (f *closingFixture) ended(id, state string) {
	f.t.Helper()
	f.exec("UPDATE agents SET state=$2,active_turn=NULL WHERE id=$1", id, state)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, id, state, false) })
}

func (f *closingFixture) used(id string, turn int) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Used(ctx, tx, id, int64(turn)) })
}

// join lets a message of somebody join a turn.
func (f *closingFixture) join(id string, turn int) {
	f.t.Helper()
	f.exec("INSERT INTO thread_items(agent_id,number,turn,kind,began_at) VALUES($1,$2,$3,'user',CURRENT_TIMESTAMP)", id, 1000+turn, turn)
}

// opened opens a turn. The number of a turn is the number of its message.
func (f *closingFixture) opened(id string, turn int) {
	f.t.Helper()
	f.exec("INSERT INTO thread_items(agent_id,number,turn,kind,began_at,turn_opened_at) VALUES($1,$2,$2,'user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", id, turn)
	f.exec("UPDATE agents SET last_turn=$2 WHERE id=$1", id, turn)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Began(ctx, tx, id, int64(turn)) })
}

func (f *closingFixture) record(on bool, key string) {
	f.t.Helper()
	req := connect.NewRequest(&v1.ConfigureSessionReportsRequest{Enabled: on})
	req.Header().Set(store.RequestKeyHeader, key)
	if _, err := f.service.ConfigureSessionReports(f.t.Context(), req); err != nil {
		f.t.Fatal(err)
	}
}

func (f *closingFixture) next(id string, want ClosingStep) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		got, request, err := f.c.Next(ctx, tx, id)
		if request != "" {
			f.requests[id] = request
		}
		if err == nil && got != want {
			f.t.Fatalf("step %d, want %d", got, want)
		}
		return err
	})
}

func (f *closingFixture) ask(id string, turn int) {
	f.t.Helper()
	f.next(id, ClosingDue)
	f.opened(id, turn)
	f.exec("UPDATE agents SET state='working',active_turn=$2 WHERE id=$1", id, turn)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.c.Asked(ctx, tx, id, f.requests[id], int64(turn), true)
	})
}

func (f *closingFixture) end(id string, outcome linkv1.TurnOutcome) {
	f.t.Helper()
	f.endWith(id, outcome, false)
}

// endWith ends the turn of a request, into which another message may have joined.
func (f *closingFixture) endWith(id string, outcome linkv1.TurnOutcome, joined bool) {
	f.t.Helper()
	f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.c.TurnEnded(ctx, tx, f.requests[id], outcome, joined)
	})
}

func (f *closingFixture) expire(id string, now time.Time, joined bool) (turn int64, active bool) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) (err error) {
		turn, active, err = f.c.Expire(ctx, tx, id, now, func(int64) (bool, error) { return joined, nil })
		return err
	})
	return turn, active
}

func (f *closingFixture) submit(id string, m *linkv1.SubmitSessionReportRequest) string {
	f.t.Helper()
	return f.submitFor(id, f.requests[id], m)
}

func (f *closingFixture) submitFor(id, request string, m *linkv1.SubmitSessionReportRequest) string {
	f.t.Helper()
	var refusal string
	f.write(func(ctx context.Context, tx *store.Tx) (err error) {
		refusal, err = SubmitAgentReport(ctx, tx, &linkv1.CallToolRequest{AgentId: id, StartId: "start", ClosingRequestId: request,
			Tool: &linkv1.CallToolRequest_SubmitSessionReport{SubmitSessionReport: m}})
		return err
	})
	return refusal
}

func (f *closingFixture) list() *v1.ListSessionReportsResponse {
	f.t.Helper()
	r, err := f.service.ListSessionReports(f.t.Context(), connect.NewRequest(&v1.ListSessionReportsRequest{}))
	if err != nil {
		f.t.Fatal(err)
	}
	return r.Msg
}

func (f *closingFixture) unfiled(id string, want v1.UnfiledReason) {
	f.t.Helper()
	for _, u := range f.list().Unfiled {
		if u.AgentId == id {
			if u.Reason != want || u.RepositoryId != "repo" {
				f.t.Fatal(u)
			}
			return
		}
	}
	if want != v1.UnfiledReason_UNFILED_REASON_UNSPECIFIED {
		f.t.Fatalf("%s is not listed as %v", id, want)
	}
}

const (
	finished = linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	failed   = linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	filed    = v1.UnfiledReason_UNFILED_REASON_UNSPECIFIED
)

func TestClosings(t *testing.T) {
	t.Parallel()
	lesson := &linkv1.SubmitSessionReportRequest{Outcome: "The check was slow", Improvement: "Split it"}
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)

			// Recording is off. Nothing is asked, and the work is never owed later.
			f.agent("quiet", "builder")
			f.work("quiet", 1)
			f.next("quiet", ClosingSettled)
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "quiet", "stopped", false) })
			if refusal := f.submit("quiet", lesson); !strings.Contains(refusal, "recording is off") {
				t.Fatal(refusal)
			}
			f.record(true, "on")
			f.next("quiet", ClosingSettled)
			if r := f.list(); len(r.Unfiled) != 0 || len(r.Reports) != 0 {
				t.Fatal(r)
			}

			// A worker owes the report of its assignment from its first turn on, whatever it does. A chat
			// that only answers owes nothing, and neither does a lead whose project is not finished.
			for _, role := range []string{"team_lead", "builder", "test_writer", "reviewer"} {
				f.agent(role, role)
				f.next(role, ClosingSettled)
				f.opened(role, 1)
				f.next(role, ClosingDue)
				f.opened(role, 2)
			}
			for _, role := range []string{"repository_chat", "project_chat", "lead"} {
				f.agent(role, role)
				f.opened(role, 1)
				f.next(role, ClosingSettled)
				f.work(role, 2)
				if role == "lead" {
					f.next(role, ClosingSettled)
					f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Finished(ctx, tx, role) })
				}
				f.next(role, ClosingDue)
			}
			// The other roles file none.
			for _, role := range []string{"explorer", "global_chat"} {
				f.agent(role, role)
				f.work(role, 1)
				f.next(role, ClosingSettled)
			}
			// Neither does the global chat that proposes the starter files of a repository.
			f.exec("INSERT INTO agents(id,project_id,machine_id,start_id,state,role) VALUES('starter',NULL,'machine','start','idle','global_chat')")
			f.write(func(ctx context.Context, tx *store.Tx) error {
				_, err := workflow.NewService(f.db).AssignConversation(ctx, tx, "starter", "", workflow.ProfileStarterChat)
				return err
			})
			f.work("starter", 1)
			f.next("starter", ClosingSettled)

			// A report in the asked turn settles it, and a second one makes no second obligation.
			f.ask("builder", 3)
			f.next("builder", ClosingWaits)
			for range 2 {
				if refusal := f.submit("builder", lesson); refusal != "" {
					t.Fatal(refusal)
				}
			}
			f.end("builder", finished)
			f.next("builder", ClosingSettled)
			f.unfiled("builder", filed)
			if n := len(f.list().Reports); n != 1 {
				t.Fatalf("%d reports", n)
			}
			// Another turn belongs to the same assignment. A new assignment owes its own report.
			f.opened("builder", 4)
			f.next("builder", ClosingSettled)
			f.assigned("builder")
			f.next("builder", ClosingSettled)
			f.exec("UPDATE agents SET state='working',active_turn=4 WHERE id='builder'")
			f.assigned("builder")
			f.next("builder", ClosingSettled)
			f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='builder'")
			f.opened("builder", 40)
			f.next("builder", ClosingDue)

			// A report that Studio did not ask for is refused, and the work stays due.
			f.exec("UPDATE agents SET state='working',active_turn=4 WHERE id='builder'")
			if refusal := f.submitFor("builder", "", lesson); !strings.Contains(refusal, "did not ask") {
				t.Fatal(refusal)
			}
			f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='builder'")
			f.next("builder", ClosingDue)
			// A request belongs to one agent.
			f.ask("builder", 5)
			if refusal := f.submitFor("lead", f.requests["builder"], lesson); !strings.Contains(refusal, "no longer waits") {
				t.Fatal(refusal)
			}

			// Studio asks once. Every way in which the request can end closes the session at once, and
			// keeps its reason.
			f.ask("lead", 3)
			f.end("lead", finished)
			f.unfiled("lead", v1.UnfiledReason_UNFILED_REASON_NOT_FILED)
			f.next("lead", ClosingSettled)

			f.ask("reviewer", 3)
			both := &linkv1.SubmitSessionReportRequest{Outcome: "x", NoLesson: "y"}
			if refusal := f.submit("reviewer", both); !strings.Contains(refusal, "not both") {
				t.Fatal(refusal)
			}
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Refused(ctx, tx, f.requests["reviewer"]) })
			f.end("reviewer", finished)
			f.unfiled("reviewer", v1.UnfiledReason_UNFILED_REASON_REFUSED)
			f.next("reviewer", ClosingSettled)

			ended := func(id string, want v1.UnfiledReason, end func()) {
				t.Helper()
				f.agent(id, "builder")
				f.work(id, 1)
				f.ask(id, 2)
				end()
				f.unfiled(id, want)
				f.next(id, ClosingSettled)
			}
			ended("broken", v1.UnfiledReason_UNFILED_REASON_TURN_FAILED, func() { f.end("broken", failed) })
			ended("limited", v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT, func() { f.end("limited", linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT) })
			ended("cancelled", v1.UnfiledReason_UNFILED_REASON_CANCELLED, func() { f.end("cancelled", linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED) })
			ended("lost", v1.UnfiledReason_UNFILED_REASON_NOT_DELIVERED, func() {
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='lost'")
				f.next("lost", ClosingSettled)
			})
			ended("silent", v1.UnfiledReason_UNFILED_REASON_NO_ANSWER, func() {
				if turn, _ := f.expire("silent", time.Now(), false); turn != 0 {
					t.Fatal("The request ended before its deadline.")
				}
				if turn, active := f.expire("silent", time.Now().Add(closingWait+time.Second), false); turn != 2 || !active {
					t.Fatal(turn, active)
				}
			})
			// Its answer arrives after Studio gave the request up.
			if refusal := f.submit("silent", lesson); !strings.Contains(refusal, "no longer waits") {
				t.Fatal(refusal)
			}

			// An account without usage is not asked.
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return f.c.NotAsked(ctx, tx, "test_writer", "usage_limit")
			})
			f.unfiled("test_writer", v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT)
			f.next("test_writer", ClosingSettled)

			// A stop interrupts the work. The resumed session is asked when it closes.
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "team_lead", "failed", true) })
			f.unfiled("team_lead", filed)
			f.ask("team_lead", 3)
			f.exec("UPDATE agents SET state='failed',active_turn=NULL WHERE id='team_lead'")
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "team_lead", "failed", true) })
			f.unfiled("team_lead", v1.UnfiledReason_UNFILED_REASON_FAILED)
			f.exec("UPDATE agents SET state='idle' WHERE id='team_lead'")
			f.ask("team_lead", 4)

			// A session that keeps failing during its request is not asked without end.
			f.end("team_lead", failed)
			f.unfiled("team_lead", v1.UnfiledReason_UNFILED_REASON_TURN_FAILED)
			f.next("team_lead", ClosingSettled)
			f.agent("crashing", "builder")
			f.work("crashing", 1)
			first := ""
			for turn := 2; turn < 2+maxClosingAttempts; turn++ {
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='crashing'")
				f.ask("crashing", turn)
				if first == "" {
					first = f.requests["crashing"]
				} else if f.requests["crashing"] != first {
					t.Fatal("The repeated request has another identifier.")
				}
				f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "crashing", "failed", true) })
			}
			f.next("crashing", ClosingSettled)
			f.unfiled("crashing", v1.UnfiledReason_UNFILED_REASON_FAILED)
		})
	}
}

// Switching recording off cancels every request at once and discards what is unsent. An answer to a
// cancelled request is never saved, also after recording is switched on again.
func TestRecordingOffCancelsClosingReports(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			var ended int
			f.service.EndClosings = func(context.Context, time.Time) error { ended++; return nil }
			f.record(true, "on")
			lesson := &linkv1.SubmitSessionReportRequest{Outcome: "The check was slow", Improvement: "Split it"}
			for _, id := range []string{"asked", "stopped", "owing", "missing"} {
				f.agent(id, "builder")
				f.work(id, 1)
			}
			f.ask("asked", 2)
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "stopped", "stopped", false) })
			f.ask("missing", 2)
			f.end("missing", finished)
			f.exec("UPDATE agents SET state='working',active_turn=1 WHERE id='owing'")

			f.record(false, "off")
			if ended != 1 {
				t.Fatalf("The running requests were ended %d times.", ended)
			}
			request := func() (r Request) {
				f.write(func(ctx context.Context, tx *store.Tx) (err error) {
					r, err = f.c.RequestTurn(ctx, tx, "asked", 2)
					return err
				})
				return r
			}
			if r := request(); !r.Asked() || r.Stands {
				t.Fatalf("The request still stands: %v", r)
			}
			refused := func() {
				t.Helper()
				for _, id := range []string{"asked", "owing"} {
					if refusal := f.submit(id, lesson); refusal == "" {
						t.Fatalf("The report of %s was accepted.", id)
					}
				}
				if r := f.list(); len(r.Unfiled) != 0 || len(r.Reports) != 0 {
					t.Fatal(r)
				}
			}
			refused()
			// The turn of the request may still run when recording is on again, and its agent may still
			// work in it.
			f.record(true, "on again")
			f.used("asked", 2)
			f.used("owing", 1)
			refused()
			if turn, active := f.expire("asked", time.Now(), false); turn != 2 || !active {
				t.Fatalf("The cancelled turn %d was not ended.", turn)
			}
			for _, id := range []string{"asked", "stopped", "owing", "missing"} {
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
				f.next(id, ClosingSettled)
			}
			// Work of a turn that begins now is recorded again.
			f.work("asked", 3)
			f.next("asked", ClosingDue)
		})
	}
}

// One report belongs to one request. The same text again in a later stretch is another
// report, and a later report never answers for an earlier stretch.
func TestReportBelongsToItsStretch(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.record(true, "on")
			f.agent("worker", "builder")
			routine := &linkv1.SubmitSessionReportRequest{NoLesson: "A routine update."}
			for i, turn := range []int{1, 3} {
				f.work("worker", turn)
				f.ask("worker", turn+1)
				for range 2 {
					if refusal := f.submit("worker", routine); refusal != "" {
						t.Fatal(refusal)
					}
				}
				if n := len(f.list().Reports); n != i+1 {
					t.Fatalf("%d reports after %d stretches", n, i+1)
				}
				other := &linkv1.SubmitSessionReportRequest{NoLesson: "Another reason."}
				if refusal := f.submit("worker", other); !strings.Contains(refusal, "already has its report") {
					t.Fatal(refusal)
				}
				f.end("worker", finished)
			}
			f.work("worker", 5)
			f.ask("worker", 6)
			f.end("worker", finished)
			f.work("worker", 7)
			f.ask("worker", 8)
			if refusal := f.submit("worker", &linkv1.SubmitSessionReportRequest{Outcome: "A new task", Improvement: "Check early"}); refusal != "" {
				t.Fatal(refusal)
			}
			f.unfiled("worker", v1.UnfiledReason_UNFILED_REASON_NOT_FILED)
			if n := len(f.list().Reports); n != 3 {
				t.Fatalf("%d reports", n)
			}
		})
	}
}

// The answer to a request can reach Studio late. Nothing but its own open request takes it, and the
// work that follows still owes its own report.
func TestLateReportSettlesNothingElse(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		for _, test := range []struct {
			name string
			// close ends the first request while its answer is on the way.
			close   func(*closingFixture)
			reports int
		}{
			{"recording off and on", func(f *closingFixture) {
				f.record(false, "off")
				f.record(true, "on again")
				f.end("worker", linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			}, 0},
			{"the turn ended", func(f *closingFixture) { f.end("worker", finished) }, 0},
			{"the deadline passed", func(f *closingFixture) {
				f.expire("worker", time.Now().Add(closingWait+time.Second), false)
				f.end("worker", linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			}, 0},
			{"answered already", func(f *closingFixture) {
				if refusal := f.submit("worker", &linkv1.SubmitSessionReportRequest{NoLesson: "The first work."}); refusal != "" {
					f.t.Fatal(refusal)
				}
				f.end("worker", finished)
			}, 1},
		} {
			t.Run(engine+"/"+test.name, func(t *testing.T) {
				t.Parallel()
				f := newClosingFixture(t, engine)
				f.record(true, "on")
				f.agent("worker", "builder")
				f.work("worker", 1)
				f.ask("worker", 2)
				first := f.requests["worker"]
				late := &linkv1.SubmitSessionReportRequest{NoLesson: "The first work."}
				test.close(f)

				f.work("worker", 3)
				f.exec("UPDATE agents SET state='working',active_turn=3 WHERE id='worker'")
				if refusal := f.submitFor("worker", first, late); (refusal == "") != (test.reports == 1) {
					t.Fatalf("The late answer got %q.", refusal)
				}
				if n := len(f.list().Reports); n != test.reports {
					t.Fatalf("%d reports, want %d", n, test.reports)
				}
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='worker'")
				f.ask("worker", 4)
				if f.requests["worker"] == first {
					t.Fatal("The new work has the request of the old work.")
				}
				// Also the open request of the new work does not take the old answer.
				if refusal := f.submitFor("worker", first, late); (refusal == "") != (test.reports == 1) {
					t.Fatalf("The late answer got %q.", refusal)
				}
				f.next("worker", ClosingWaits)
				if refusal := f.submit("worker", &linkv1.SubmitSessionReportRequest{NoLesson: "The second work."}); refusal != "" {
					t.Fatal(refusal)
				}
				if n := len(f.list().Reports); n != test.reports+1 {
					t.Fatalf("%d reports, want %d", n, test.reports+1)
				}
			})
		}
	}
}

// The deadline belongs to the turn. A saved report does not remove it, and it does not remove the
// report. The turn that a message joined has no deadline.
func TestFiledTurnKeepsItsDeadline(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.record(true, "on")
			filedTurn := func(id string) {
				t.Helper()
				f.agent(id, "project_chat")
				f.work(id, 1)
				f.ask(id, 2)
				if refusal := f.submit(id, &linkv1.SubmitSessionReportRequest{NoLesson: "Routine work of " + id}); refusal != "" {
					t.Fatal(refusal)
				}
			}
			// The deadline counts from the request, so each check takes its time after it.
			late := func() time.Time { return time.Now().Add(closingWait + time.Second) }
			filedTurn("stuck")
			if turn, _ := f.expire("stuck", time.Now(), false); turn != 0 {
				t.Fatal("The turn ended before its deadline.")
			}
			if turn, active := f.expire("stuck", late(), false); turn != 2 || !active {
				t.Fatal("The turn has no deadline after its report.", turn, active)
			}
			if turn, _ := f.expire("stuck", late(), false); turn != 0 {
				t.Fatal("The turn was ended twice.")
			}
			f.unfiled("stuck", filed)

			filedTurn("ended")
			f.end("ended", finished)
			if turn, _ := f.expire("ended", late(), false); turn != 0 {
				t.Fatal("The deadline outlived its turn.")
			}
			f.next("ended", ClosingSettled)

			filedTurn("joined")
			f.join("joined", 2)
			f.used("joined", 2)
			if turn, _ := f.expire("joined", late(), true); turn != 0 {
				t.Fatal("The deadline ended the turn of another message.")
			}
			f.endWith("joined", finished, true)
			f.next("joined", ClosingSettled)
			if n := len(f.list().Reports); n != 3 {
				t.Fatalf("%d reports", n)
			}
		})
	}
}

// Messages that join the turns of a request are answered. They make no other request, and Studio asks
// only once more.
func TestQuestionsMakeNoOtherRequest(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		for _, role := range []string{"project_chat", "builder", "lead"} {
			t.Run(engine+"/"+role, func(t *testing.T) {
				t.Parallel()
				f := newClosingFixture(t, engine)
				f.record(true, "on")
				f.agent("agent", role)
				f.work("agent", 1)
				if role == "lead" {
					f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Finished(ctx, tx, "agent") })
				}
				first := ""
				for turn := 2; turn < 2+maxClosingAttempts; turn++ {
					f.ask("agent", turn)
					if first == "" {
						first = f.requests["agent"]
					} else if f.requests["agent"] != first {
						t.Fatal("The repeated request has another identifier.")
					}
					f.join("agent", turn)
					// Also a command for the answer belongs to the request.
					f.used("agent", turn)
					if ended, _ := f.expire("agent", time.Now().Add(time.Hour), true); ended != 0 {
						t.Fatal("The deadline ended the turn of another message.")
					}
					f.next("agent", ClosingWaits)
					if turn < 1+maxClosingAttempts {
						f.endWith("agent", finished, true)
						f.unfiled("agent", filed)
						// A turn in between, and a late record of an earlier command, change nothing.
						f.opened("agent", 100+turn)
						f.used("agent", 1)
					}
				}
				f.endWith("agent", finished, true)
				f.unfiled("agent", v1.UnfiledReason_UNFILED_REASON_NOT_FILED)
				f.opened("agent", 200)
				f.next("agent", ClosingSettled)
				if n := len(f.list().Unfiled); n != 1 {
					t.Fatalf("%d missing reports", n)
				}
			})
		}
	}
}

// One request at the end covers every assignment since the last report. It names them, each keeps its
// own record, and the list shows which report covers it.
func TestOneRequestCoversSeveralAssignments(t *testing.T) {
	t.Parallel()
	lesson := func(text string) *linkv1.SubmitSessionReportRequest {
		return &linkv1.SubmitSessionReportRequest{NoLesson: text}
	}
	file := func(f *closingFixture, text string) {
		f.t.Helper()
		if refusal := f.submit("worker", lesson(text)); refusal != "" {
			f.t.Fatal(refusal)
		}
		f.end("worker", finished)
	}
	// covers checks the assignments of the saved reports, the newest first, and of the missing ones.
	covers := func(f *closingFixture, reports, missing [][]string) {
		f.t.Helper()
		list := f.list()
		var gotReports, gotMissing [][]string
		for _, r := range list.Reports {
			gotReports = append(gotReports, r.Assignments)
		}
		for _, r := range list.Unfiled {
			gotMissing = append(gotMissing, r.Assignments)
		}
		if fmt.Sprintf("%q", gotReports) != fmt.Sprintf("%q", reports) || fmt.Sprintf("%q", gotMissing) != fmt.Sprintf("%q", missing) {
			f.t.Fatalf("The reports cover %q and the missing ones %q, want %q and %q.", gotReports, gotMissing, reports, missing)
		}
	}
	// given gives the worker the tasks one after the other, each with a turn of its own.
	given := func(f *closingFixture, from, to int) (names []string) {
		f.t.Helper()
		for number := from; number <= to; number++ {
			names = append(names, f.task("worker", number))
			f.opened("worker", number)
		}
		return names
	}
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		for name, test := range map[string]func(*closingFixture){
			"six reviews in a row": func(f *closingFixture) {
				six := given(f, 1, 6)
				f.ask("worker", 7)
				f.names("worker", six...)
				file(f, "Six routine reviews.")
				f.next("worker", ClosingSettled)
				covers(f, [][]string{six}, nil)
			},
			"an assignment without a turn": func(f *closingFixture) {
				name := f.task("worker", 1)
				f.next("worker", ClosingSettled)
				f.opened("worker", 1)
				next := f.task("worker", 2)
				f.ask("worker", 2)
				f.names("worker", name)
				file(f, "The first review.")
				f.next("worker", ClosingSettled)
				f.opened("worker", 3)
				f.ask("worker", 4)
				f.names("worker", next)
			},
			"an assignment without a turn when the request is repeated": func(f *closingFixture) {
				first := given(f, 1, 1)
				f.ask("worker", 2)
				f.endWith("worker", finished, true)
				later := f.task("worker", 2)
				f.ask("worker", 3)
				f.names("worker", first...)
				file(f, "The first review.")
				f.next("worker", ClosingSettled)
				f.opened("worker", 4)
				f.ask("worker", 5)
				f.names("worker", later)
			},
			"an assignment after the request, and a late receipt": func(f *closingFixture) {
				first := given(f, 1, 2)
				f.ask("worker", 3)
				request := f.requests["worker"]
				later := f.task("worker", 4)
				f.end("worker", finished)
				covers(f, nil, [][]string{first})
				f.next("worker", ClosingDue)
				f.names("worker", later)
				if refusal := f.submitFor("worker", request, lesson("Late.")); !strings.Contains(refusal, "no longer waits") {
					f.t.Fatal(refusal)
				}
				f.ask("worker", 5)
				if f.requests["worker"] == request {
					f.t.Fatal("The later assignment has the request of the earlier ones.")
				}
				if refusal := f.submitFor("worker", request, lesson("Late.")); !strings.Contains(refusal, "no longer waits") {
					f.t.Fatal(refusal)
				}
				file(f, "The later review.")
				covers(f, [][]string{{later}}, [][]string{first})
			},
			"a request that a message interrupted": func(f *closingFixture) {
				first := given(f, 1, 1)
				f.ask("worker", 2)
				request := f.requests["worker"]
				f.endWith("worker", finished, true)
				later := given(f, 3, 3)
				f.ask("worker", 4)
				if f.requests["worker"] != request {
					f.t.Fatal("The repeated request has another identifier.")
				}
				f.names("worker", first...)
				file(f, "The first review.")
				f.ask("worker", 5)
				f.names("worker", later...)
				file(f, "The second review.")
				covers(f, [][]string{later, first}, nil)
			},
			"a stop before the request": func(f *closingFixture) {
				both := given(f, 1, 2)
				f.ended("worker", "stopped")
				covers(f, nil, [][]string{both})
				f.unfiled("worker", v1.UnfiledReason_UNFILED_REASON_STOPPED)
			},
			"a crash before the request, a resume and another assignment": func(f *closingFixture) {
				both := given(f, 1, 2)
				f.ended("worker", "failed")
				covers(f, nil, [][]string{both})
				f.unfiled("worker", v1.UnfiledReason_UNFILED_REASON_FAILED)
				f.exec("UPDATE agents SET state='idle' WHERE id='worker'")
				all := append(both, given(f, 3, 3)...)
				f.ask("worker", 4)
				f.names("worker", all...)
				file(f, "Three reviews.")
				covers(f, [][]string{all}, nil)
			},
			"an account without usage": func(f *closingFixture) {
				both := given(f, 1, 2)
				f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.NotAsked(ctx, tx, "worker", "usage_limit") })
				covers(f, nil, [][]string{both})
			},
			"recording off and on": func(f *closingFixture) {
				saved := given(f, 1, 2)
				f.ask("worker", 3)
				file(f, "Two reviews.")
				given(f, 4, 5)
				f.record(false, "off")
				f.record(true, "on again")
				f.next("worker", ClosingSettled)
				covers(f, [][]string{saved}, nil)
				later := given(f, 6, 7)
				f.ask("worker", 8)
				f.names("worker", later...)
				file(f, "Two more reviews.")
				covers(f, [][]string{later, saved}, nil)
			},
			"work without a task": func(f *closingFixture) {
				f.assigned("worker")
				f.opened("worker", 1)
				f.exec("UPDATE agents SET state='working',active_turn=1 WHERE id='worker'")
				claimed := f.task("worker", 1)
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='worker'")
				f.next("worker", ClosingDue)
				f.names("worker", claimed)
				f.assigned("worker")
				f.opened("worker", 2)
				f.ask("worker", 3)
				f.names("worker", claimed, "The work without a task on the board")
				file(f, "Two kinds of work.")
				covers(f, [][]string{{claimed, ""}}, nil)
			},
		} {
			t.Run(engine+"/"+name, func(t *testing.T) {
				t.Parallel()
				f := newClosingFixture(t, engine)
				f.record(true, "on")
				f.agent("worker", "reviewer")
				test(f)
			})
		}
	}
}

// The removal of a machine settles every request of its agents. A saved report stays, and no deadline
// does. The agents of the other machines keep theirs.
func TestRemovedMachineSettlesItsRequests(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.record(true, "on")
			for _, id := range []string{"asked", "due", "filed", "other", "archived"} {
				f.agent(id, "builder")
				f.work(id, 1)
			}
			f.exec("UPDATE agents SET machine_id='another' WHERE id='other'")
			for _, id := range []string{"asked", "filed", "other", "archived"} {
				f.ask(id, 2)
			}
			if refusal := f.submit("filed", &linkv1.SubmitSessionReportRequest{NoLesson: "Routine."}); refusal != "" {
				t.Fatal(refusal)
			}
			f.exec("UPDATE agents SET chat_retired=true WHERE id='archived'")
			f.exec("UPDATE agents SET state='failed',active_turn=NULL WHERE machine_id='machine'")
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.MachineRemoved(ctx, tx, "machine") })
			for _, id := range []string{"asked", "due", "archived"} {
				f.unfiled(id, v1.UnfiledReason_UNFILED_REASON_MACHINE_REMOVED)
			}
			f.unfiled("filed", filed)
			f.unfiled("other", filed)
			if r := f.list(); len(r.Reports) != 1 || len(r.Unfiled) != 3 {
				t.Fatal(r)
			}
			if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				late, err := f.c.Overdue(ctx, tx, time.Now().Add(time.Hour))
				if err == nil && !slices.Equal(late, []ClosingAgent{{"another", "other"}}) {
					t.Fatalf("%v still wait for a turn.", late)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if refusal := f.submit("asked", &linkv1.SubmitSessionReportRequest{NoLesson: "Late."}); !strings.Contains(refusal, "no longer waits") {
				t.Fatal(refusal)
			}
		})
	}
}

// Only an edit, a command or a change of the board of its own makes an agent without an assignment
// owe a report. An agent that may only read owes nothing for its commands.
func TestOwnWorkOwesAReport(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.record(true, "on")
			board := func(id string) {
				f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.ChangedBoard(ctx, tx, id) })
			}
			use := func(id string) { f.used(id, 1) }
			for _, test := range []struct {
				id, role, project string
				readOnly          bool
				do                func(string)
				want              ClosingStep
			}{
				{"chat", "project_chat", "project", false, use, ClosingDue},
				{"repository chat", "repository_chat", "project", false, board, ClosingDue},
				{"repository agent", "lead", "repository", false, use, ClosingDue},
				{"repository agent on the board", "lead", "repository", false, board, ClosingDue},
				{"read-only chat", "project_chat", "project", true, use, ClosingSettled},
				{"project lead", "lead", "project", false, use, ClosingSettled},
				{"project lead on the board", "lead", "project", false, board, ClosingSettled},
			} {
				f.agentIn(test.id, test.role, test.project)
				if test.readOnly {
					f.exec("UPDATE agents SET permission_level=$2 WHERE id=$1", test.id, int32(v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
				}
				f.opened(test.id, 1)
				f.next(test.id, ClosingSettled)
				test.do(test.id)
				f.next(test.id, test.want)
			}
		})
	}
}

// A wait ends with one message when its place is free, and the wait of an ended lead lasts until the
// lead is resumed.
func TestFreePlaces(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.agent("lead", "lead")
			f.agent("worker", "builder")
			f.exec("UPDATE agents SET state='stopped',holds_folder=true WHERE id='worker'")
			await := func(agent string) {
				f.write(func(ctx context.Context, tx *store.Tx) error {
					return f.c.AwaitPlace(ctx, tx, "machine", agent, "lead")
				})
			}
			free := func(what string, room bool, want ...FreePlace) {
				t.Helper()
				f.write(func(ctx context.Context, tx *store.Tx) error {
					got, err := f.c.FreePlaces(ctx, tx, "machine", room)
					if err == nil && !slices.Equal(got, want) {
						t.Fatalf("%s: %v, want %v", what, got, want)
					}
					for _, place := range got {
						err = errors.Join(err, f.c.Heard(ctx, tx, "machine", place, room))
					}
					return err
				})
			}
			await("")
			await("worker")
			free("a full machine and a held folder", false)
			f.exec("UPDATE agents SET holds_folder=false,resume_mark='with_turn' WHERE id='worker'")
			free("an agent that Studio resumes", false)
			f.exec("UPDATE agents SET resume_mark=NULL WHERE id='worker'")
			f.exec("UPDATE agents SET state='failed' WHERE id='lead'")
			free("an ended lead", true)
			f.exec("UPDATE agents SET state='idle' WHERE id='lead'")
			free("both waits", true, FreePlace{"lead", "worker", "Builder 1"})
			free("no wait", true)
			await("")
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.GotPlace(ctx, tx, "lead", "worker") })
			free("a lead that got its place", true)
			await("")
			f.write(func(ctx context.Context, tx *store.Tx) error {
				waited, err := f.c.WaitedMachines(ctx, tx)
				if err != nil || !slices.Equal(waited, []string{"machine"}) {
					t.Fatal(waited, err)
				}
				leads, err := f.c.PlacesGone(ctx, tx, "machine")
				if err == nil && !slices.Equal(leads, []string{"lead"}) {
					t.Fatal(leads)
				}
				return errors.Join(err, f.c.HeardGone(ctx, tx, "machine", "lead"))
			})
			free("a removed machine", true)

			// A lead that ended hears of the removal after its resume. A lead of that machine is never
			// resumed, so its wait ends.
			f.agent("away", "lead")
			f.exec("UPDATE agents SET state='failed',machine_id='another' WHERE id='away'")
			f.agent("gone", "lead")
			f.exec("UPDATE agents SET state='failed' WHERE id IN ('gone','lead')")
			gone := func(want ...string) {
				t.Helper()
				f.write(func(ctx context.Context, tx *store.Tx) error {
					leads, err := f.c.PlacesGone(ctx, tx, "machine")
					if err == nil && !slices.Equal(leads, want) {
						t.Fatalf("%v hear of the removal, want %v.", leads, want)
					}
					for _, lead := range leads {
						err = errors.Join(err, f.c.HeardGone(ctx, tx, "machine", lead))
					}
					return err
				})
			}
			for _, lead := range []string{"away", "gone"} {
				f.write(func(ctx context.Context, tx *store.Tx) error {
					return errors.Join(f.c.AwaitPlace(ctx, tx, "machine", "", lead), f.c.AwaitPlace(ctx, tx, "third", "", lead))
				})
			}
			gone()
			// The lead of the removed machine waits for no other machine either.
			var waits string
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT string_agg(lead_id||' '||machine_id, ', ' ORDER BY machine_id) FROM session_closing_waits").Scan(&waits)
			})
			if waits != "away machine, away third" {
				t.Fatal(waits)
			}
			f.exec("UPDATE agents SET state='idle' WHERE id IN ('away','gone')")
			gone("away")
			gone()
		})
	}
}

// The profile that a run pinned decides who owes a report, not a role. An agent whose profile lacks
// the tool or its permission is never asked. A later version of the profile changes nothing for the run.
func TestPinnedProfileDecidesWhoReports(t *testing.T) {
	t.Parallel()
	for _, engine := range []string{"SQLite", "PostgreSQL"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t, engine)
			f.record(true, "on")
			profile := func(id string, version int, tools, permissions string) {
				t.Helper()
				body := fmt.Appendf(nil, `{"id":%q,"name":%q,"prompt":"Work.","tools":[%s],"permissions":[%s]}`, id, id, tools, permissions)
				f.exec(`INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', $1, $2, $1, $3, $4, 'approved', CURRENT_TIMESTAMP)`, id, version, body, make([]byte, 32))
			}
			const tool, permission = `"submit_session_report"`, `"session.record"`
			profile("reports", 1, tool, permission)
			profile("no-tool", 1, "", permission)
			profile("no-permission", 1, tool, "")
			agents := []*v1.WorkflowAgent{{Id: "main", Profile: "reports", Folder: v1.AgentFolder_AGENT_FOLDER_OWN, Work: v1.AgentWork_AGENT_WORK_BUILD}}
			for _, id := range []string{"no-tool", "no-permission", "reports"} {
				agents = append(agents, &v1.WorkflowAgent{Id: "place-" + id, Profile: id, Folder: v1.AgentFolder_AGENT_FOLDER_OWN, Work: v1.AgentWork_AGENT_WORK_BUILD})
			}
			for _, a := range agents {
				a.WorkArea = v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND
			}
			agents[0].Starts = []string{"place-no-tool", "place-no-permission", "place-reports"}
			workflowtest.Run(t, f.db, "project", &v1.Workflow{Version: 1, Id: "small", Name: "Small", Agents: agents, Steps: []*v1.WorkflowStep{
				{Id: "draft", Name: "Draft", Agent: "main", Instructions: "Draft."}, {Id: "check", Name: "Check", Agent: "main", Instructions: "Check.", After: []string{"draft"}}}})
			// Later versions swap the tool between the profiles.
			profile("reports", 2, "", "")
			profile("no-tool", 2, tool, permission)
			assign := func(id, place, step string, attempt int) {
				t.Helper()
				f.write(func(ctx context.Context, tx *store.Tx) error {
					run, err := workflowtest.RunOf(ctx, tx, "project")
					if err != nil {
						return err
					}
					_, err = workflow.NewService(f.db).Assign(ctx, tx, run, id, place, step, attempt)
					return err
				})
			}
			for id, want := range map[string]ClosingStep{"no-tool": ClosingSettled, "no-permission": ClosingSettled, "reports": ClosingDue} {
				f.exec("INSERT INTO agents(id,project_id,machine_id,start_id,state,role) VALUES($1,'project','machine','start','idle','builder')", id)
				assign(id, "place-"+id, "", 0)
				f.work(id, 1)
				f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.ChangedBoard(ctx, tx, id) })
				f.next(id, want)
				f.write(func(ctx context.Context, tx *store.Tx) error {
					if files, err := f.c.Files(ctx, tx, id); err != nil || files != (want == ClosingDue) {
						t.Fatalf("%s files %v, %v", id, files, err)
					}
					return nil
				})
			}

			// The lead of a workflow without phases owes one report for each attempt of a step.
			f.exec("INSERT INTO agents(id,project_id,machine_id,start_id,state,role) VALUES('main','project','machine','start','idle','lead')")
			turn := 0
			for _, step := range []struct {
				id      string
				attempt int
				name    string
			}{{"draft", 1, "Draft"}, {"draft", 2, "Draft"}, {"check", 1, "Check"}} {
				assign("main", "main", step.id, step.attempt)
				f.next("main", ClosingSettled)
				f.opened("main", turn+1)
				f.opened("main", turn+2)
				f.ask("main", turn+3)
				f.names("main", step.name)
				if refusal := f.submit("main", &linkv1.SubmitSessionReportRequest{NoLesson: "Nothing new."}); refusal != "" {
					t.Fatal(refusal)
				}
				f.end("main", linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				f.opened("main", turn+4)
				f.next("main", ClosingSettled)
				turn += 4
			}
		})
	}
}
