package architecture

import (
	"context"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestImportRefreshSQLite(t *testing.T) {
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "refresh.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(ctx, projects.Migrations()); err != nil {
		t.Fatal(err)
	}
	s := Service{limits: Limits{MaxScanBytes: 1 << 20}}
	w := importWatch{Project: "p", Repo: "repo", Since: "base"}
	if err = db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE architecture_graphs(repository_id text,job_id text,seq int,scan blob);
 INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit,import_extras)
 VALUES ('p','repo','folder','machine','lead','Import','Goal','import','topic','main','base','{"path":"PATH_CHOOSE_NOW","cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","selected":true}]}');
 INSERT INTO import_discovery(project_id,part,state,job_id) VALUES ('p','architecture','mapped','job');
 INSERT INTO import_local_delivery(project_id,base_commit,base_branch,delivered_commit) VALUES ('p','base','main','studio')`); err != nil {
			return err
		}
		scan := &link.ArchitectureScan{Version: scanVersion, Files: []*link.ArchitectureScanFile{{Path: "api/main.go"}}}
		if _, err := tx.Exec(ctx, "INSERT INTO architecture_graphs VALUES('repo','job',1,$1)", packScan(t, scan)); err != nil {
			return err
		}
		for _, tc := range []struct {
			archived, compared bool
			want               webv1.ImportStatus
			cursor             string
		}{
			{true, true, webv1.ImportStatus_IMPORT_STATUS_COMPLETE, "new"},
			{false, false, webv1.ImportStatus_IMPORT_STATUS_COMPLETE, ""},
			{true, false, webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH, "new"},
		} {
			data, _ := proto.Marshal(&link.ImportSession{Report: "saved", Archived: tc.archived})
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=2,import_session=$1", data); err != nil {
				return err
			}
			if err := s.applyImportCommits(ctx, tx, w, &link.ArchitectureProbeReply{Revision: "new", ImportCompared: tc.compared}); err != nil {
				return err
			}
			var got int32
			var cursor string
			if err := tx.QueryRow(ctx, "SELECT import_status,import_checked_commit FROM projects").Scan(&got, &cursor); err != nil {
				return err
			}
			if webv1.ImportStatus(got) != tc.want || cursor != tc.cursor {
				t.Fatal(tc, got, cursor)
			}
		}
		for _, status := range []webv1.ImportStatus{webv1.ImportStatus_IMPORT_STATUS_COMPLETE, webv1.ImportStatus_IMPORT_STATUS_PARTIAL, webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS} {
			data, err := proto.Marshal(&link.ImportSession{Report: "saved", Archived: true})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=$1,import_session=$2", int32(status), data); err != nil {
				return err
			}
			probe := &link.ArchitectureProbeReply{Revision: "new", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{

				{Hash: "external", Paths: []string{"web2/other.ts", "web/new.ts", "api/main.go"}}}}
			if err = s.applyImportCommits(ctx, tx, w, probe); err != nil {
				return err
			}
			var got int32
			if err = tx.QueryRow(ctx, "SELECT import_status,import_session FROM projects").Scan(&got, &data); err != nil {
				return err
			}
			if status == webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS {
				if webv1.ImportStatus(got) != status {
					t.Fatal(got)
				}
				continue
			}
			session := new(link.ImportSession)
			if err = proto.Unmarshal(data, session); err != nil {
				return err
			}
			if webv1.ImportStatus(got) != webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH || session.Report != "saved" || session.GetRemaining().GetRevision() != "new" || !session.Remaining.GetArchitecture() || len(session.Remaining.GetCells()) != 1 || len(session.Remaining.GetChangedPaths()) != 2 {
				t.Fatal(got, session)
			}
		}
		// A newer import claims the slot while a probe of the completed one is in flight.
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_status=2;
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit)
 VALUES ('q','repo','folder','machine','second','Later import','Goal','import','other','main','base')`); err != nil {
			return err
		}
		if err := s.applyImportCommits(ctx, tx, w, &link.ArchitectureProbeReply{Revision: "late"}); err != nil {
			return err
		}
		var status int32
		if err := tx.QueryRow(ctx, "SELECT import_status FROM projects WHERE id='p'").Scan(&status); err != nil {
			return err
		}
		if webv1.ImportStatus(status) != webv1.ImportStatus_IMPORT_STATUS_COMPLETE {
			t.Fatal("late probe reopened the predecessor")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	request := &link.ArchitectureProbe{}
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error { return s.importTips(ctx, tx, w.Repo, request) }); err != nil || len(request.ImportTips) != 1 || request.ImportTips[0].DeliveryBase != "base" || request.ImportTips[0].Commit != "studio" {
		t.Fatal(request, err)
	}
}
