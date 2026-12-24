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
	closingItems = `CREATE TABLE thread_items(agent_id text,number bigint,turn bigint,kind text,tool_kind integer,began_at timestamptz)`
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
	f.items++
	f.exec("INSERT INTO thread_items VALUES($1,$2,$3,'tools',$4,CURRENT_TIMESTAMP)", id, f.items, turn, int32(kind))
	f.exec("UPDATE agents SET last_turn=$2 WHERE id=$1", id, turn)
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
	f.exec("UPDATE agents SET state='working',active_turn=$2,last_turn=$2 WHERE id=$1", id, turn)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Asked(ctx, tx, id, int64(turn)) })
}

func (f *closingFixture) end(id string, turn int, outcome linkv1.TurnOutcome) {
	f.t.Helper()
	f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
	f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.TurnEnded(ctx, tx, id, int64(turn), outcome) })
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

func (f *closingFixture) unfiled(id string, want v1.UnfiledReason, pending bool) {
	f.t.Helper()
	for _, u := range f.list().Unfiled {
		if u.AgentId == id {
			if u.Reason != want || u.Pending != pending || u.RepositoryId != "repo" {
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
			for _, role := range []string{"explorer", "global_chat"} {
				f.agent(role, role)
				f.work(role, 1, edit)
				f.next(role, ClosingSettled)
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
			f.unfiled("builder", filed, false)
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

			// A finished turn without a report is asked once.
			f.ask("lead", 3)
			f.end("lead", 3, finished)
			f.unfiled("lead", v1.UnfiledReason_UNFILED_REASON_NOT_FILED, false)
			f.next("lead", ClosingSettled)
			// A later report answers for it.
			f.exec("UPDATE agents SET state='working',active_turn=4,last_turn=4 WHERE id='lead'")
			if refusal := f.submit("lead", lesson); refusal != "" {
				t.Fatal(refusal)
			}
			f.unfiled("lead", filed, false)

			// A refusal, a failure and a lost request are tried a bounded number of times.
			f.ask("reviewer", 3)
			f.exec("UPDATE agents SET state='working' WHERE id='reviewer'")
			both := &linkv1.SubmitSessionReportRequest{Outcome: "x", NoLesson: "y"}
			if refusal := f.submit("reviewer", both); !strings.Contains(refusal, "not both") {
				t.Fatal(refusal)
			}
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Refused(ctx, tx, "reviewer") })
			f.end("reviewer", 3, finished)
			f.unfiled("reviewer", v1.UnfiledReason_UNFILED_REASON_REFUSED, true)
			f.next("reviewer", ClosingWaits)
			due := func() {
				f.exec("UPDATE session_closings SET retry_at=$1 WHERE state='waiting'", time.Now().Add(-time.Minute))
			}
			due()
			f.ask("reviewer", 4)
			f.end("reviewer", 4, failed)
			f.unfiled("reviewer", v1.UnfiledReason_UNFILED_REASON_TURN_FAILED, true)
			due()
			f.ask("reviewer", 5)
			f.exec("UPDATE agents SET state='idle',active_turn=NULL WHERE id='reviewer'")
			f.next("reviewer", ClosingWaits)
			f.unfiled("reviewer", v1.UnfiledReason_UNFILED_REASON_NOT_DELIVERED, false)
			f.next("reviewer", ClosingSettled)

			// An account without usage counts as an attempt.
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return f.c.NotAsked(ctx, tx, "test_writer", "usage_limit")
			})
			f.unfiled("test_writer", v1.UnfiledReason_UNFILED_REASON_USAGE_LIMIT, true)

			// A stop interrupts the work. The resumed session is asked when it closes.
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "team_lead", "failed", true) })
			f.unfiled("team_lead", filed, false)
			f.ask("team_lead", 3)
			f.exec("UPDATE agents SET state='failed',active_turn=NULL WHERE id='team_lead'")
			f.write(func(ctx context.Context, tx *store.Tx) error { return f.c.Ended(ctx, tx, "team_lead", "failed", true) })
			f.unfiled("team_lead", v1.UnfiledReason_UNFILED_REASON_FAILED, false)
			f.exec("UPDATE agents SET state='idle' WHERE id='team_lead'")
			f.ask("team_lead", 4)

			// Switching recording off drops every open request and the list.
			f.record(false, "off")
			if r := f.list(); len(r.Unfiled) != 0 {
				t.Fatal(r.Unfiled)
			}
			f.end("team_lead", 4, finished)
			f.next("team_lead", ClosingSettled)
			f.record(true, "on again")
			f.next("team_lead", ClosingSettled)
		})
	}
}
