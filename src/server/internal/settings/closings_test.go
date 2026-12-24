package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// The columns of the other parts' tables that the closing reports read.
const (
	closingAgents = `CREATE TABLE agents(id text PRIMARY KEY,project_id text,machine_id text,start_id text,state text,role text,
 last_turn bigint NOT NULL DEFAULT 0,active_turn bigint,chat_retired boolean NOT NULL DEFAULT false)`
	closingItems = `CREATE TABLE thread_items(agent_id text,number bigint,turn bigint,kind text,tool_kind integer,began_at timestamptz,turn_opened_at timestamptz)`
)

type closingFixture struct {
	t       *testing.T
	db      *store.Store
	service *Service
	c       *Closings
	items   int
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
		if err = db.Migrate(ctx, Migrations()); err != nil {
			t.Fatal(err)
		}
	} else {
		db = migrated.NewStore(t, "closings", Migrations())
	}
	f := &closingFixture{t: t, db: db, service: NewService(db, nil, nil, ctx, Options{}), c: &Closings{}}
	f.write(func(ctx context.Context, tx *store.Tx) error {
		for _, q := range []string{closingAgents, closingItems,
			"CREATE TABLE projects(id text PRIMARY KEY,repository_id text)", "CREATE TABLE chats(agent_id text PRIMARY KEY,repository_id text)",
			"INSERT INTO projects VALUES('project','repo')"} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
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
	f.exec("INSERT INTO agents(id,project_id,machine_id,start_id,state,role) VALUES($1,'project','machine','start','idle',$2)", id, role)
}

func (f *closingFixture) work(id string, turn int, kind linkv1.ToolKind) {
	f.t.Helper()
	f.opened(id, turn)
	f.tool(id, turn, kind)
}

// opened opens a turn. The number of a turn is the number of its message.
func (f *closingFixture) opened(id string, turn int) {
	f.t.Helper()
	f.exec("INSERT INTO thread_items(agent_id,number,turn,kind,began_at,turn_opened_at) VALUES($1,$2,$2,'user',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", id, turn)
	f.exec("UPDATE agents SET last_turn=$2 WHERE id=$1", id, turn)
}

func (f *closingFixture) tool(id string, turn int, kind linkv1.ToolKind) {
	f.t.Helper()
	f.items++
	f.exec("INSERT INTO thread_items(agent_id,number,turn,kind,tool_kind,began_at) VALUES($1,$2,$3,'tools',$4,CURRENT_TIMESTAMP)", id, 1000+f.items, turn, int32(kind))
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
		got, err := f.c.Next(ctx, tx, id)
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
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Asked(ctx, tx, id, int64(turn), true) })
}

func (f *closingFixture) end(id string, turn int, outcome linkv1.TurnOutcome) {
	f.t.Helper()
	f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return f.c.TurnEnded(ctx, tx, id, int64(turn), outcome, false)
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
	var refusal string
	f.write(func(ctx context.Context, tx *store.Tx) (err error) {
		refusal, err = SubmitAgentReport(ctx, tx, "machine", &linkv1.CallToolRequest{AgentId: id, StartId: "start",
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
	edit     = linkv1.ToolKind_TOOL_KIND_EDIT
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
			f.work("quiet", 1, edit)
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

			// Every role that can report owes one after real work. Reading owes nothing.
			for _, role := range []string{"lead", "team_lead", "builder", "test_writer", "reviewer", "repository_chat", "project_chat"} {
				f.agent(role, role)
				f.work(role, 1, linkv1.ToolKind_TOOL_KIND_READ)
				f.next(role, ClosingSettled)
				f.work(role, 2, edit)
				f.next(role, ClosingDue)
			}
			// The other roles file none, also when they call the tool.
			for _, role := range []string{"explorer", "global_chat"} {
				f.agent(role, role)
				f.work(role, 1, edit)
				f.next(role, ClosingSettled)
				f.exec("UPDATE agents SET state='working',active_turn=1 WHERE id=$1", role)
				if refusal := f.submit(role, lesson); !strings.Contains(refusal, "files no closing report") {
					t.Fatal(refusal)
				}
			}

			// A report in the asked turn settles it, and a second one makes no second obligation.
			f.ask("builder", 3)
			f.next("builder", ClosingWaits)
			for range 2 {
				if refusal := f.submit("builder", lesson); refusal != "" {
					t.Fatal(refusal)
				}
			}
			f.end("builder", 3, finished)
			f.next("builder", ClosingSettled)
			f.unfiled("builder", filed)
			if n := len(f.list().Reports); n != 1 {
				t.Fatalf("%d reports", n)
			}
			// New work is a new stretch.
			f.work("builder", 4, edit)
			f.next("builder", ClosingDue)

			// An early report needs no request.
			f.agent("early", "reviewer")
			f.work("early", 1, edit)
			f.exec("UPDATE agents SET state='working',active_turn=1 WHERE id='early'")
			if refusal := f.submit("early", &linkv1.SubmitSessionReportRequest{NoLesson: "A routine rename."}); refusal != "" {
				t.Fatal(refusal)
			}
			f.end("early", 1, finished)
			f.next("early", ClosingSettled)
			if refusal := f.submit("lead", lesson); !strings.Contains(refusal, "working agent") {
				t.Fatal(refusal)
			}

			// Studio asks once. Every way in which the request can end closes the session at once, and
			// keeps its reason.
			f.ask("lead", 3)
			f.end("lead", 3, finished)
			f.unfiled("lead", v1.UnfiledReason_UNFILED_REASON_NOT_FILED)
			f.next("lead", ClosingSettled)

			f.ask("reviewer", 3)
			both := &linkv1.SubmitSessionReportRequest{Outcome: "x", NoLesson: "y"}
			if refusal := f.submit("reviewer", both); !strings.Contains(refusal, "not both") {
				t.Fatal(refusal)
			}
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Refused(ctx, tx, "reviewer") })
			f.end("reviewer", 3, finished)
			f.unfiled("reviewer", v1.UnfiledReason_UNFILED_REASON_REFUSED)
			f.next("reviewer", ClosingSettled)

			ended := func(id string, want v1.UnfiledReason, end func()) {
				t.Helper()
				f.agent(id, "builder")
				f.work(id, 1, edit)
				f.ask(id, 2)
				end()
				f.unfiled(id, want)
				f.next(id, ClosingSettled)
			}
			ended("broken", v1.UnfiledReason_UNFILED_REASON_TURN_FAILED, func() { f.end("broken", 2, failed) })
			ended("limited", v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT, func() { f.end("limited", 2, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT) })
			ended("cancelled", v1.UnfiledReason_UNFILED_REASON_CANCELLED, func() { f.end("cancelled", 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED) })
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
			if refusal := f.submit("silent", lesson); !strings.Contains(refusal, "no new work") {
				t.Fatal(refusal)
			}

			// An account without usage is not asked.
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return f.c.NotAsked(ctx, tx, "test_writer", "usage_limit")
			})
			f.unfiled("test_writer", v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT)
			f.next("test_writer", ClosingSettled)

			// A message that joins the turn makes it a working turn. It has no deadline, and Studio
			// asks again when the session closes the next time.
			f.agent("joined", "project_chat")
			f.work("joined", 1, edit)
			f.ask("joined", 2)
			if turn, _ := f.expire("joined", time.Now().Add(time.Hour), true); turn != 0 {
				t.Fatal("The deadline ended the turn of another message.")
			}
			f.next("joined", ClosingWaits)
			f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='joined'")
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return f.c.TurnEnded(ctx, tx, "joined", 2, finished, true)
			})
			f.unfiled("joined", filed)
			f.next("joined", ClosingDue)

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
			f.end("team_lead", 4, failed)
			f.unfiled("team_lead", v1.UnfiledReason_UNFILED_REASON_TURN_FAILED)
			f.next("team_lead", ClosingSettled)
			f.agent("crashing", "builder")
			f.work("crashing", 1, edit)
			for turn := 2; turn < 2+maxClosingAttempts; turn++ {
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='crashing'")
				f.ask("crashing", turn)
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
				f.work(id, 1, edit)
			}
			f.ask("asked", 2)
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "stopped", "stopped", false) })
			f.ask("missing", 2)
			f.end("missing", 2, finished)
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
			if r := request(); !r.Asked || r.Stands {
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
			f.tool("asked", 2, edit)
			f.tool("owing", 1, edit)
			refused()
			if turn, active := f.expire("asked", time.Now(), false); turn != 2 || !active {
				t.Fatalf("The cancelled turn %d was not ended.", turn)
			}
			for _, id := range []string{"asked", "stopped", "owing", "missing"} {
				f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
				f.next(id, ClosingSettled)
			}
			// Work of a turn that begins now is recorded again.
			f.work("asked", 3, edit)
			f.next("asked", ClosingDue)
		})
	}
}

// One receipt belongs to one stretch of work. The same text again in a later stretch is another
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
				f.work("worker", turn, edit)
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
				f.end("worker", turn+1, finished)
			}
			f.work("worker", 5, edit)
			f.ask("worker", 6)
			f.end("worker", 6, finished)
			f.work("worker", 7, edit)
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
