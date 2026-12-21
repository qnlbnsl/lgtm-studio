package teams_test

import (
	"context"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

func TestReadImportExtras(t *testing.T) {
	db := migrated.NewStore(t, "teams_import_extras", projects.Migrations(), agents.Migrations(), teams.Migrations())
	checkReadImportExtras(t, db)
}

func TestReadImportExtrasSQLite(t *testing.T) {
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "extras.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), teams.Migrations()); err != nil {
		t.Fatal(err)
	}
	checkReadImportExtras(t, db)
}

func checkReadImportExtras(t *testing.T, db *store.Store) {
	t.Helper()
	f := toolsFixture{db: db, part: teams.New(nil)}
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
	req := &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "read", Tool: &link.CallToolRequest_ReadImportExtras{ReadImportExtras: &link.ReadImportExtrasRequest{}}}
	reply, err := f.call(t, req)
	got := reply.GetReadImportExtras()
	if err != nil || got.GetExtras() != nil || got.GetInventory().GetHead() != "head" || len(got.Inventory.Components) != 1 ||
		len(got.Inventory.Components[0].Subpaths) != 2 || got.Inventory.Components[0].Subpaths[1].Name != "clients/mobile" {
		t.Fatal("missing inventory before Products", reply, err)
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
		if err != nil || reply.GetReadImportExtras() == nil || reply.GetReadImportExtras().TestingCandidate != tc.want || reply.GetReadImportExtras().Extras != nil {
			t.Fatalf("%s: unexpected testing candidate: %v, %v", tc.name, reply, err)
		}
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{"path":"PATH_AS_YOU_GO","cells":[{"component":"clients/web","part":"IMPORT_PART_TESTS"}]}',import_tests_as_you_go=true WHERE id='project'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	req.CallId = "read-confirmed"
	reply, err = f.call(t, req)
	got = reply.GetReadImportExtras()
	if err != nil || !got.GetTestsAsYouGo() || got.GetExtras().GetPath() != web.ImportExtras_PATH_AS_YOU_GO || len(got.Extras.Cells) != 1 {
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
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "finish.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(ctx, projects.Migrations(), agents.Migrations(), teams.Migrations()); err != nil {
		t.Fatal(err)
	}
	checkReadImportExtras(t, db)
	if err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE project_stages(project_id text,phase_id text,end_result_agreed boolean);
 CREATE TABLE sprints(project_id text,phase_id text,accepted_sha256 blob);
 INSERT INTO project_stages VALUES('project','define',false);
 UPDATE projects SET import_extras='';`)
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
