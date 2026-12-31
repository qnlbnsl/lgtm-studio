package teams_test

import (
	"context"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The last step of the discovery follows the settled parts and the products. The draft of the lead
// completes it, and so does the end of its turn, unless the turn goes on after a usage limit.
func TestImportFinalize(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), previews.Migrations(), requests.Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkImportFinalize(t, migrated.NewStore(t, "teams_import_finalize", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		checkImportFinalize(t, migrated.OpenSQLite(t, parts...))
	})
}

func checkImportFinalize(t *testing.T, db *store.Store) {
	seedImportLead(t, db)
	notices := teams.NewNotices(nil)
	notices.SetImportBoard(board.New(db, nil, workflow.NewService(db)))
	write := func(run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
	}
	want := func(step string, want bool) {
		t.Helper()
		var got bool
		write(func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT import_finalized FROM projects WHERE id='project'").Scan(&got)
		})
		if got != want {
			t.Fatalf("%s: finalized is %v, want %v.", step, got, want)
		}
	}
	draft := func() {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error { return importscope.Finalize(ctx, tx, "project") })
	}
	ends := func(outcome link.TurnOutcome) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error {
			return notices.LeadChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, WorkerID: "lead", ProjectLead: true, Outcome: outcome})
		})
	}
	exec("INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256) VALUES ('project','repo','define',$1)", make([]byte, 32))
	exec("INSERT INTO import_discovery(project_id,part,state) VALUES ('project','products','reported'),('project','architecture','working')")
	draft()
	want("A draft before the map", false)
	exec("UPDATE import_discovery SET state='mapped' WHERE part='architecture'")
	draft()
	want("A draft before the products", false)
	exec("UPDATE import_discovery SET single_product=true WHERE part='products'")
	ends(link.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	want("A turn that goes on after the reset", false)
	draft()
	want("The draft after the products", true)
	exec("UPDATE projects SET import_finalized=false")
	exec("UPDATE import_discovery SET single_product=false")
	exec("INSERT INTO import_choices(project_id,kind,request_id) VALUES ('project','products','question')")
	ends(link.TurnOutcome_TURN_OUTCOME_FINISHED)
	want("The end of the turn after the question", true)
}
