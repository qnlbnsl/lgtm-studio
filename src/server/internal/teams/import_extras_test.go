package teams_test

import (
	"context"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

func TestReadImportExtras(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "teams_import_extras", projects.Migrations(), agents.Migrations(), teams.Migrations(), board.Migrations(), previews.Migrations())
	checkReadImportExtras(t, db)
}

func TestReadImportExtrasSQLite(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "extras.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), teams.Migrations(), board.Migrations(), previews.Migrations()); err != nil {
		t.Fatal(err)
	}
	checkReadImportExtras(t, db)
}

func seedImportLead(t *testing.T, db *store.Store) {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit,import_extras_inventory)
VALUES ('project','repo','folder','machine-1','lead','Project','Goal','import','topic','main','head','{"head":"head","components":[{"name":"clients","subpaths":[{"name":"clients/web"},{"name":"clients/mobile"}]}]}');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision)
VALUES ('lead','project','machine-1','Lead','codex',1,'working',true,'start','run',1,1,1,1,1);
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('lead',1,1,transaction_timestamp(),1,'user','Import this repository.');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func checkReadImportExtras(t *testing.T, db *store.Store) {
	t.Helper()
	seedImportLead(t, db)
	f := toolsFixture{db: db, part: teams.New(nil)}
	req := &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "read", Tool: &link.CallToolRequest_ReadImportExtras{ReadImportExtras: &link.ReadImportExtrasRequest{}}}
	reply, err := f.call(t, req)
	got := reply.GetReadImportExtras()
	if err != nil || got.GetExtras() != nil || got.GetInventory().GetHead() != "head" || len(got.Inventory.Components) != 1 ||
		len(got.Inventory.Components[0].Subpaths) != 2 || got.Inventory.Components[0].Subpaths[1].Name != "clients/mobile" {
		t.Fatal("missing inventory before Products", reply, err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,setup_policy) VALUES ('project','manual');
 INSERT INTO previews(id,project_id,name,command,port,machine_id,state,error)
 VALUES('01800000-0000-7000-8000-000000000001','project','Screen','start',3200,'machine-1','failed','untrusted');
 INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id)
 SELECT id,'team','/tree','launch' FROM previews`)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=$1", int32(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED)); err != nil {
			return err
		}
		data, err := proto.Marshal(&link.ImportSession{Remaining: &link.ImportRemainder{Revision: "updated"}})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE projects SET import_session=$1 WHERE id='project'", data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	req.CallId = "read-preview"
	reply, err = f.call(t, req)
	got = reply.GetReadImportExtras()
	if err != nil || got.GetPreviewFailure().GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || got.GetRemaining().GetRevision() != "updated" {
		t.Fatal(reply, err)
	}
	invalid := "invalid"
	valid := `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./..."]},"needs":{"tools":["go>=1.22"]}}]}`
	for _, tc := range []struct {
		name    string
		file    *string
		markers []string
		want    bool
	}{
		{"unsupported", nil, []string{"Cargo.toml"}, false},
		{"invalid-file-overrides-preset", &invalid, []string{"go.mod"}, false},
		{"committed", &valid, nil, true},
		{"supported", nil, []string{"go.mod"}, true},
	} {
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "DELETE FROM import_options WHERE project_id='project'"); err != nil {
				return err
			}
			return testruns.StageImport(ctx, tx, "project", tc.file, tc.markers, nil, "")
		}); err != nil {
			t.Fatal(err)
		}
		req.CallId = tc.name
		reply, err = f.call(t, req)
		if err != nil || reply.GetReadImportExtras() == nil || reply.GetReadImportExtras().PreviewFailure != nil || reply.GetReadImportExtras().TestingCandidate != tc.want || reply.GetReadImportExtras().Extras != nil {
			t.Fatalf("%s: unexpected testing candidate: %v, %v", tc.name, reply, err)
		}
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[{"component":"clients/web","part":"IMPORT_PART_TESTS","timing":"TIMING_AS_YOU_GO"}]}' WHERE id='project'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	req.CallId = "read-confirmed"
	reply, err = f.call(t, req)
	got = reply.GetReadImportExtras()
	if err != nil || len(got.GetExtras().GetCells()) != 1 || got.Extras.Cells[0].Timing != web.ImportExtraChoice_TIMING_AS_YOU_GO {
		t.Fatal(reply, err)
	}
	req.RunId = "stale"
	reply, err = f.call(t, req)
	if err == nil && reply.GetRefusal() == nil {
		t.Fatal("a stale run read the decision")
	}
}

type importStopRecorder struct {
	fakeRepositories
	stopped []string
}

func (r *importStopRecorder) StopProject(_ context.Context, _ *store.Tx, id string) error {
	r.stopped = append(r.stopped, id)
	return nil
}

func TestSQLiteFinishImportReceipt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "finish.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(ctx, projects.Migrations(), agents.Migrations(), teams.Migrations(), board.Migrations(), previews.Migrations()); err != nil {
		t.Fatal(err)
	}
	seedImportLead(t, db)
	if err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256)
 VALUES('project','repo','define',zeroblob(32))`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f := toolsFixture{db: db, part: teams.New(nil)}
	stops := &importStopRecorder{}
	f.part.SetRepositories(stops)
	req := &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "finish", Tool: &link.CallToolRequest_FinishImport{FinishImport: &link.FinishImportRequest{SessionReport: "Discovery was interrupted."}}}
	for range 2 {
		reply, err := f.call(t, req)
		if err != nil || reply.GetFinishImport().GetStatus() != web.ImportStatus_IMPORT_STATUS_PARTIAL {
			t.Fatal(reply, err)
		}
	}
	if len(stops.stopped) != 1 || stops.stopped[0] != "project" {
		t.Fatal(stops.stopped)
	}
	req.CallId = "again"
	reply, err := f.call(t, req)
	if err != nil || reply.GetRefusal() == nil {
		t.Fatal(reply, err)
	}
}
