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
		if _, err := tx.Exec(ctx, `CREATE TABLE agents(id text,state text);
 CREATE TABLE link_commands(id text PRIMARY KEY,outcome text,expires_at timestamptz);
 CREATE TABLE architecture_graphs(repository_id text,job_id text,seq int,scan blob);
 INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit,import_extras)
 VALUES ('p','repo','folder','machine','lead','Import','Goal','import','topic','main','base','{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"web/later","part":"IMPORT_PART_INTERFACE","timing":2},
 {"component":"web/skip","part":"IMPORT_PART_INTERFACE","timing":3}]}');
 INSERT INTO import_discovery(project_id,part,state,job_id) VALUES ('p','architecture','mapped','job');
 INSERT INTO studio_history(repository_id,commit_id,delivery_base) VALUES ('repo','studio','base')`); err != nil {
			return err
		}
		scan := &link.ArchitectureScan{Version: scanVersion, Files: []*link.ArchitectureScanFile{{Path: "api/main.go"}}}
		if _, err := tx.Exec(ctx, "INSERT INTO architecture_graphs VALUES('repo','job',1,$1)", packScan(t, scan)); err != nil {
			return err
		}
		request := &link.ArchitectureProbe{ImportSince: w.Since}
		if err := s.importTips(ctx, tx, w.Repo, request); err != nil {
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
			if err := s.applyImportCommits(ctx, tx, w, request, &link.ArchitectureProbeReply{Revision: "new", ImportCompared: tc.compared}); err != nil {
				return err
			}
			var got int32
			var cursor string
			if err := tx.QueryRow(ctx, "SELECT import_status,import_checked_commit FROM projects").Scan(&got, &cursor); err != nil {
				return err
			}
			if tc.want == webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH {
				if err := tx.QueryRow(ctx, "SELECT import_session FROM projects").Scan(&data); err != nil {
					return err
				}
				session := new(link.ImportSession)
				if err := proto.Unmarshal(data, session); err != nil || len(session.GetRemaining().GetCells()) != 1 || session.Remaining.Cells[0].Timing != webv1.ImportExtraChoice_TIMING_NOW {
					t.Fatal(session, err)
				}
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

				{Hash: "external", Paths: []string{"web2/other.ts", "web/new.ts", "web/later/new.ts", "web/skip/new.ts", "api/main.go"}}}}
			if err = s.applyImportCommits(ctx, tx, w, request, probe); err != nil {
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
		// A cell that misses its first evidence is not a changed cell.
		web := &webv1.ImportExtraChoice{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}
		for path, unaffected := range map[string]int{"api/main.go": 1, "web/new.ts": 0} {
			data, err := proto.Marshal(&link.ImportSession{Archived: true, Remaining: &link.ImportRemainder{Cells: []*webv1.ImportExtraChoice{web}}})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=$1,import_session=$2", int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL), data); err != nil {
				return err
			}
			if err := s.applyImportCommits(ctx, tx, w, request, &link.ArchitectureProbeReply{Revision: "new", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Hash: "external", Paths: []string{path}}}}); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE import_status=$1", int32(webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH)).Scan(&data); err != nil {
				return err
			}
			session := new(link.ImportSession)
			if err := proto.Unmarshal(data, session); err != nil || len(session.Remaining.GetCells()) != 1 || len(session.Remaining.UnaffectedCells) != unaffected {
				t.Fatal(path, session, err)
			}
		}
		// A base change outside the selected paths still blocks the
		// pinned delivery of a Partial import.
		partial, _ := proto.Marshal(&link.ImportSession{Archived: true, Remaining: &link.ImportRemainder{Delivery: true}})
		if _, err := tx.Exec(ctx, `INSERT INTO import_local_delivery(project_id,base_commit,base_branch) VALUES ('p','base','main');
 UPDATE projects SET import_session=$1,import_status=$2,import_checked_commit=''`, partial, int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL)); err != nil {
			return err
		}
		if err := s.applyImportCommits(ctx, tx, w, request, &link.ArchitectureProbeReply{Revision: "later", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Hash: "later", Paths: []string{"other.go"}}}}); err != nil {
			return err
		}
		var saved []byte
		if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE import_status=$1 AND import_checked_commit='later'", int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL)).Scan(&saved); err != nil {
			return err
		}
		got := new(link.ImportSession)
		if err := proto.Unmarshal(saved, got); err != nil || got.GetRemaining().GetRevision() != "later" || len(got.Remaining.Cells) != 0 || !got.Remaining.Delivery {
			t.Fatal(got, err)
		}
		// The runner has merged, but the server has not heard the result.
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_status=2,import_checked_commit='';
 INSERT INTO link_commands VALUES('cmd',NULL,clock_timestamp() + interval '20 seconds');
 INSERT INTO project_merges(project_id,state,target,requested_at,machine_id,operation_id,command_id)
 VALUES('p','merging','main',clock_timestamp(),'machine','op','cmd')`); err != nil {
			return err
		}
		checkDropped := func() error {
			if err := s.applyImportCommits(ctx, tx, w, request, &link.ArchitectureProbeReply{Revision: "late"}); err != nil {
				return err
			}
			var cursor string
			if err := tx.QueryRow(ctx, "SELECT import_checked_commit FROM projects").Scan(&cursor); err != nil {
				return err
			}
			if cursor != "" {
				t.Fatal("stale comparison advanced the cursor", cursor)
			}
			return nil
		}
		if err := checkDropped(); err != nil {
			return err
		}
		checkResumed := func() error {
			probe := &link.ArchitectureProbeReply{Revision: "outside", ImportCompared: true,
				ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{"api/main.go"}}}}
			if err := s.applyImportCommits(ctx, tx, w, request, probe); err != nil {
				return err
			}
			var status int32
			var cursor string
			if err := tx.QueryRow(ctx, "SELECT import_status,import_checked_commit FROM projects WHERE id='p'").Scan(&status, &cursor); err != nil {
				return err
			}
			if webv1.ImportStatus(status) != webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH || cursor != "outside" {
				t.Fatal("a stalled merge hid the outside change", status, cursor)
			}
			_, err := tx.Exec(ctx, "UPDATE projects SET import_status=2,import_checked_commit='',import_session=$1 WHERE id='p'", partial)
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE link_commands SET expires_at=clock_timestamp() - interval '1 second'"); err != nil {
			return err
		}
		if err := checkResumed(); err != nil {
			return err
		}
		// A recent approval of an older request still protects the merge.
		if _, err := tx.Exec(ctx, `UPDATE project_merges SET state='waiting',delivery_phase='merge',
 requested_at=clock_timestamp() - interval '1 hour',decided_at=clock_timestamp()`); err != nil {
			return err
		}
		if err := checkDropped(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE project_merges SET decided_at=clock_timestamp() - interval '2 minutes',
 delivery_error='Retrying',delivery_next=clock_timestamp() + interval '15 seconds'`); err != nil {
			return err
		}
		if err := checkResumed(); err != nil {
			return err
		}
		// A later request has already replaced the first merge's mutable row.
		if _, err := tx.Exec(ctx, `UPDATE project_merges SET delivery_phase='',merge_commit=NULL;
 INSERT INTO studio_history(repository_id,commit_id) VALUES('repo','merge1'),('repo','merge2')`); err != nil {
			return err
		}
		if err := checkDropped(); err != nil {
			return err
		}
		request.ImportTips = nil
		if err := s.importTips(ctx, tx, w.Repo, request); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO agents VALUES('lead','starting')"); err != nil {
			return err
		}
		if err := checkDropped(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped'"); err != nil {
			return err
		}
		// A newer import claims the slot while a probe of the completed one is in flight.
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_status=2;
 INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit)
 VALUES ('q','repo','folder','machine','second','Later import','Goal','import','other','main','base')`); err != nil {
			return err
		}
		if err := s.applyImportCommits(ctx, tx, w, request, &link.ArchitectureProbeReply{Revision: "late"}); err != nil {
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
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error { return s.importTips(ctx, tx, w.Repo, request) }); err != nil || len(request.ImportTips) != 3 || !request.ImportTips[0].ProjectMerge || !request.ImportTips[1].ProjectMerge || request.ImportTips[2].DeliveryBase != "base" || request.ImportTips[2].Commit != "studio" {
		t.Fatal(request, err)
	}
}
