package requests

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestReconsiderPreviews(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), serverlink.Migrations(), projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkReconsiderPreviews(t, migrated.NewStore(t, "reconsider_previews", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "previews.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), parts...); err != nil {
			t.Fatal(err)
		}
		checkReconsiderPreviews(t, db)
	})
}

func checkReconsiderPreviews(t *testing.T, db *store.Store) {
	s := &Service{registry: machines.NewRegistry()}
	var notices int
	s.SetExtrasNotice(func(context.Context, *store.Tx, string, string, string, string) error { notices++; return nil })
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "Laptop", TokenID: newID(t)})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit,import_scope_ready,import_extras)
 VALUES ('p','repo','folder',$1,'lead','Import','Goal','import','import','main','request','head',true,
 '{"cells":[{"component":"web","part":"IMPORT_PART_TESTS","timing":1},{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}],"suites":["unit"],"agents":7}')`, machine.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,testing,setup_policy) VALUES('p','baseline','skip');
 INSERT INTO import_discovery(project_id,part,state,single_product) VALUES('p','products','reported',true);`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256) VALUES('p','repo','import',$1)", make([]byte, 32)); err != nil {
			return err
		}
		send := func(tests, ui web.ImportExtraChoice_Timing, reconsider bool) error {
			_, err := s.finishExtras(ctx, tx, &web.FinishImportExtrasRequest{ProjectId: "p", ReconsiderPreviews: reconsider, Extras: &web.ImportExtras{Cells: []*web.ImportExtraChoice{
				{Component: "web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: tests}, {Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: ui}}}})
			return err
		}
		ask := func() error {
			req := &link.AskOwnerRequest{ImportChoice: "environment", Question: "May Studio run the previews?"}
			return importForm(ctx, tx, "p", "lead", req, &link.QuestionAsked{Questions: []*link.Question{{}}})
		}
		const now, later = web.ImportExtraChoice_TIMING_NOW, web.ImportExtraChoice_TIMING_AS_YOU_GO
		if err := send(now, later, false); !errors.Is(err, errNotWaiting) {
			t.Fatal("changed confirmed Extras without the decision", err)
		}
		if err := send(later, later, true); !errors.Is(err, errNotOffered) {
			t.Fatal("the decision about previews changed the tests", err)
		}
		if err := ask(); err == nil {
			t.Fatal("asked again while the refusal stands")
		}
		if err := send(now, now, true); err != nil || notices != 1 {
			t.Fatal("the owner could not select again", notices, err)
		}
		if err := ask(); err != nil {
			t.Fatal("the permission for the new selection cannot be asked", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		if err := send(now, later, true); err != nil || notices != 2 {
			t.Fatal("the owner could not move the interface to later", notices, err)
		}
		if err := send(now, later, true); err != nil || notices != 2 {
			t.Fatal("a repeated decision changed the outcome", notices, err)
		}
		if err := ask(); err == nil {
			t.Fatal("moving the interface to later allowed the question about previews again")
		}
		if err := send(now, now, true); err != nil || notices != 3 {
			t.Fatal("the owner could not select the interface again", notices, err)
		}
		if err := ask(); err != nil {
			t.Fatal("the permission for the new selection cannot be asked", err)
		}
		if err := send(now, later, true); !errors.Is(err, errNotWaiting) {
			t.Fatal("changed the selection without a refusal", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		if err := send(now, later, true); err != nil {
			return err
		}
		var raw string
		var ready bool
		if err := tx.QueryRow(ctx, "SELECT import_extras,import_scope_ready FROM projects WHERE id='p'").Scan(&raw, &ready); err != nil {
			return err
		}
		if saved, err := importscope.DecodeExtras(raw); err != nil || ready || len(saved.Suites) != 1 || saved.Cells[0].Timing != now || saved.Cells[1].Timing != later || saved.Agents != 7 {
			t.Fatal(saved, ready, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%#v", err)
	}
}
