package architecture

import (
	"context"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestImportRefreshSQLite(t *testing.T) {
	ctx := t.Context()
	db := migrated.OpenSQLite(t, projects.Migrations())
	s := Service{limits: Limits{MaxScanBytes: 1 << 20}}
	w := importWatch{Project: "p", Repo: "repo", Since: "base"}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE agents(id text,state text);
 CREATE TABLE ui_flows(repository_id text,screen_key text,destination_key text);
 CREATE TABLE ui_items(repository_id text DEFAULT 'repo',inventory_project text DEFAULT 'p',cell text DEFAULT 'web',item_key text,source_path text,component_name text DEFAULT '',route text DEFAULT '',screen_ids text DEFAULT '',capture blob,source_commit text DEFAULT 'base',verified_through text DEFAULT '');
 CREATE TABLE mockup_revisions(scope text,revision int,record blob);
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
		if err := s.importTips(ctx, tx, w, request); err != nil {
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
		if err := s.importTips(ctx, tx, w, request); err != nil {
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
		testSelectiveImport(t, ctx, tx, &s, w, request)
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
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error { return s.importTips(ctx, tx, w, request) }); err != nil || len(request.ImportTips) != 3 || !request.ImportTips[0].ProjectMerge || !request.ImportTips[1].ProjectMerge || request.ImportTips[2].DeliveryBase != "base" || request.ImportTips[2].Commit != "studio" {
		t.Fatal(request, err)
	}
}

// Neither the summary of the first twenty paths nor the placement list alone
// determines which states are still current.
func testSelectiveImport(t *testing.T, ctx context.Context, tx *store.Tx, s *Service, w importWatch, request *link.ArchitectureProbe) {
	t.Helper()
	if _, err := tx.Exec(ctx, `
 INSERT INTO ui_items(item_key,source_path,component_name) VALUES
 ('cart-open','web/kit.tsx','Cart'),('cart-closed','web/kit.tsx','Cart'),('login','web/kit.tsx','Login'),('button','web/button.tsx','Button');
 INSERT INTO ui_items(item_key,source_path,route,screen_ids,capture) VALUES
 ('cart-page','web/app.tsx','/cart','cart','{"script":{"route":"/cart"}}'),
 ('home-page','web/app.tsx','/home','home','{"script":{"route":"/home","instances":[{"key":"cart-open"}]}}'),
 ('login-page','web/app.tsx','/login','login','{"script":{"route":"/login","instances":[{"key":"login"}]}}'),
 ('unknown-page','web/app.tsx','/unknown','','{"script":{"route":"/unknown"}}'),
 ('bad-page','web/app.tsx','/bad','login','bad'),
 ('ambiguous-page','web/lazy.tsx','/lazy','login','{"script":{"route":"/lazy"}}'),
 ('flow-page','web/app.tsx','/flow','login','{"script":{"route":"/flow"}}');
 INSERT INTO ui_flows VALUES ('repo','flow-page','cart-page')
 `); err != nil {
		t.Fatal(err)
	}
	mock, err := proto.Marshal(&link.RecordMocksRequest{
		Screens:    []*link.MockScreenRecord{{Id: "cart"}, {Id: "home"}, {Id: "login"}},
		Components: []*link.MockComponentRecord{{SourcePath: "web/kit.tsx", Name: "Cart", ScreenIds: []string{"cart"}}, {SourcePath: "web/kit.tsx", Name: "Login", ScreenIds: []string{"login"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES('project:p',1,$1)", mock); err != nil {
		t.Fatal(err)
	}
	request.ImportTips = nil
	if err := s.importTips(ctx, tx, w, request); err != nil || len(request.ImportComponents) != 3 || !slices.Equal(request.ImportDependencySources, []string{"web/app.tsx", "web/button.tsx", "web/kit.tsx", "web/lazy.tsx"}) {
		t.Fatal(request, err)
	}
	cart := &link.ImportComponent{SourcePath: "web/kit.tsx", Name: "Cart"}
	login := &link.ImportComponent{SourcePath: "web/kit.tsx", Name: "Login"}
	probe := &link.ArchitectureProbeReply{Revision: "new", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{"web/kit.tsx"}}},
		IndependentSources: []string{"web/app.tsx", "web/button.tsx"}, ChangedComponents: []*link.ImportComponent{cart}, UnchangedComponents: []*link.ImportComponent{login}, AnalyzedPaths: []string{"web/kit.tsx"}}
	for _, tc := range []struct {
		name string
		edit func(*link.ArchitectureProbeReply)
		want []string
	}{
		{"outside shared style", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = []string{"shared/theme.css"}
			p.AnalyzedPaths = nil
			p.UnchangedComponents = nil
			p.ChangedComponents = nil
		}, nil},
		{"complete", func(*link.ArchitectureProbeReply) {}, []string{"button", "login", "login-page"}},
		{"markdown may be rendered by an unrelated route", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "README.md")
		}, nil},
		{"backend beside component", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "api/main.go")
		}, []string{"button", "login", "login-page"}},
		{"backend inside selected cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/server.go")
		}, nil},
		{"readme inside selected cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/README.md")
		}, nil},
		{"backend inside skipped nested cell", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/skip/server.go")
		}, []string{"button", "login", "login-page"}},
		{"style beside component", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "shared/theme.css")
		}, nil},
		{"unknown dependencies", func(p *link.ArchitectureProbeReply) { p.IndependentSources = nil }, []string{"login"}},
		{"non-functional change", func(p *link.ArchitectureProbeReply) {
			p.IndependentSources = nil
			p.UnchangedComponents = append(p.UnchangedComponents, cart)
			p.ChangedComponents = nil
		}, []string{"ambiguous-page", "button", "cart-closed", "cart-open", "cart-page", "flow-page", "home-page", "login", "login-page"}},
		{"truncated", func(p *link.ArchitectureProbeReply) { p.ImportCommitsTruncated = true }, nil},
		{"missing", func(p *link.ArchitectureProbeReply) { p.ChangedComponents = nil }, nil},
		{"conflicting", func(p *link.ArchitectureProbeReply) { p.UnchangedComponents = append(p.UnchangedComponents, cart) }, nil},
		{"unreported", func(p *link.ArchitectureProbeReply) { p.AnalyzedPaths = nil }, nil},
		{"multiple edited modules", func(p *link.ArchitectureProbeReply) {
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/button.tsx")
			p.AnalyzedPaths = append(p.AnalyzedPaths, "web/button.tsx")
			p.ChangedComponents = append(p.ChangedComponents, &link.ImportComponent{SourcePath: "web/button.tsx", Name: "Button"})
			p.IndependentSources = nil
		}, nil},
		{"additional path", func(p *link.ArchitectureProbeReply) {
			for i := 0; i < 20; i++ {
				p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/kit-"+string(rune('a'+i))+".tsx")
			}
			p.ImportCommits[0].Paths = append(p.ImportCommits[0].Paths, "web/app.tsx")
		}, nil},
	} {
		next := proto.Clone(probe).(*link.ArchitectureProbeReply)
		tc.edit(next)
		data, err := proto.Marshal(&link.ImportSession{Archived: true, Remaining: &link.ImportRemainder{UnaffectedUiKeys: []string{"stale"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=2,import_session=$1", data); err != nil {
			t.Fatal(err)
		}
		if err := s.applyImportCommits(ctx, tx, w, request, next); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE id='p' AND import_checked_commit='new' AND import_status=4").Scan(&data); err != nil {
			t.Fatal(tc.name, err)
		}
		session := new(link.ImportSession)
		if err := proto.Unmarshal(data, session); err != nil {
			t.Fatal(err)
		}
		if tc.name == "complete" {
			var carried []string
			rows, err := tx.Query(ctx, "SELECT item_key FROM ui_items WHERE verified_through='new' ORDER BY item_key")
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var key string
				if err := rows.Scan(&key); err != nil {
					t.Fatal(err)
				}
				carried = append(carried, key)
			}
			rows.Close()
			if err := rows.Err(); err != nil || !slices.Equal(carried, tc.want) {
				t.Fatal("wrong evidence advanced with the cursor", carried, err)
			}
		}
		if got := session.GetRemaining().GetUnaffectedUiKeys(); !slices.Equal(got, tc.want) {
			t.Errorf("%s kept %v, want %v", tc.name, got, tc.want)
		}
	}
	// Shared assets may live outside every selected source directory.
	for _, file := range []string{"shared/brand.otf", "shared/mascot.gif", "shared/strings.yaml", "shared/labels.yml", "shared/theme.pcss", "shared/unknown.texture"} {
		data, err := proto.Marshal(&link.ImportSession{Archived: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=2,import_session=$1", data); err != nil {
			t.Fatal(err)
		}
		next := &link.ArchitectureProbeReply{Revision: "asset", ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{file}}}}
		if err := s.applyImportCommits(ctx, tx, w, request, next); err != nil {
			t.Fatal(err)
		}
		var status int32
		if err := tx.QueryRow(ctx, "SELECT import_status,import_session FROM projects WHERE id='p'").Scan(&status, &data); err != nil {
			t.Fatal(err)
		}
		session := new(link.ImportSession)
		if err := proto.Unmarshal(data, session); err != nil {
			t.Fatal(err)
		}
		left := session.GetRemaining()
		if webv1.ImportStatus(status) != webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH || len(left.GetCells()) != 1 || left.Cells[0].Component != "web" || len(left.GetUnaffectedUiKeys()) != 0 {
			t.Errorf("shared input %s escaped refresh: %v %v", file, status, left)
		}
	}
	testUnrelatedImportCommits(t, ctx, tx, s, w)
	// A delayed probe cannot apply after the inventory was replaced.
	data, err := proto.Marshal(&link.ImportSession{Archived: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=2,import_session=$1", data); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET source_path='web/replacement.tsx' WHERE item_key='login-page'"); err != nil {
		t.Fatal(err)
	}
	if err := s.applyImportCommits(ctx, tx, w, request, probe); err != nil {
		t.Fatal(err)
	}
	var cursor string
	if err := tx.QueryRow(ctx, "SELECT import_checked_commit FROM projects WHERE id='p'").Scan(&cursor); err != nil || cursor != "" {
		t.Fatal("stale source probe advanced", cursor, err)
	}
}

// The partial inventory remains usable after an unrelated change, followed
// by a map-only refresh. An item with no proof at the old cursor stays stale.
func testUnrelatedImportCommits(t *testing.T, ctx context.Context, tx *store.Tx, s *Service, w importWatch) {
	t.Helper()
	data, err := proto.Marshal(&link.ImportSession{Archived: true, Remaining: &link.ImportRemainder{Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: webv1.ImportExtraChoice_TIMING_NOW}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='',import_status=$1,import_session=$2", int32(webv1.ImportStatus_IMPORT_STATUS_PARTIAL), data); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE ui_items SET verified_through='';
 UPDATE ui_items SET source_commit='older' WHERE item_key='login';
 UPDATE ui_items SET source_commit='' WHERE item_key='cart-open'`); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		path, revision string
		status         webv1.ImportStatus
	}{
		{"go.sum", "notes", webv1.ImportStatus_IMPORT_STATUS_PARTIAL},
		{"api/main.go", "map", webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH},
	} {
		request := &link.ArchitectureProbe{ImportSince: w.Since}
		if err := s.importTips(ctx, tx, w, request); err != nil {
			t.Fatal(err)
		}
		probe := &link.ArchitectureProbeReply{Revision: step.revision, ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{step.path}}}}
		if err := s.applyImportCommits(ctx, tx, w, request, probe); err != nil {
			t.Fatal(err)
		}
		var cursor string
		if err := tx.QueryRow(ctx, "SELECT import_checked_commit FROM projects WHERE id='p' AND import_status=$1", int32(step.status)).Scan(&cursor); err != nil || cursor != step.revision {
			t.Fatal(step, cursor, err)
		}
		for key, want := range map[string]string{"button": step.revision, "login": "", "cart-open": ""} {
			var got string
			if err := tx.QueryRow(ctx, "SELECT verified_through FROM ui_items WHERE item_key=$1", key).Scan(&got); err != nil || got != want {
				t.Errorf("after %s %s was verified through %q, want %q: %v", step.path, key, got, want, err)
			}
		}
		w.Since = step.revision
	}
}

func TestImportProbeFrameLimit(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations())
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE ui_items(repository_id text,inventory_project text,source_path text,component_name text);
 WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<450)
 INSERT INTO ui_items SELECT 'repo','p',printf('web/%050d.tsx',i),printf('Button%d',i) FROM n`); err != nil {
			return err
		}
		w := importWatch{Repo: "repo", Project: "p", Path: strings.Repeat("x", 2048)}
		for _, tc := range []struct{ tips, keepTips, keepComponents int }{{0, 0, 450}, {100, 100, 0}, {1600, 0, 0}} {
			req := &link.ArchitectureProbe{ImportSince: strings.Repeat("a", 40)}
			for range tc.tips {
				req.ImportTips = append(req.ImportTips, &link.ImportHistoryTip{Commit: strings.Repeat("b", 40)})
			}
			if err := importComponents(ctx, tx, w, req); err != nil {
				return err
			}
			if !fitsImportProbe(w.Path, req) || len(req.ImportComponents) != tc.keepComponents || len(req.ImportDependencySources) != tc.keepComponents || len(req.ImportTips) != tc.keepTips {
				t.Fatalf("%d tips: got %d components, %d paths, %d tips", tc.tips, len(req.ImportComponents), len(req.ImportDependencySources), len(req.ImportTips))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
