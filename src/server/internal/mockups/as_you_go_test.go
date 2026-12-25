package mockups

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestOriginalScreen(t *testing.T) {
	t.Parallel()
	checkOriginalScreen(t, migrated.NewStore(t, "original_screen", projects.Migrations(), agents.Migrations(), board.Migrations(), Migrations()))
}
func TestSQLiteOriginalScreen(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), board.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	checkOriginalScreen(t, db)
}
func checkOriginalScreen(t *testing.T, db *store.Store) {
	ctx := t.Context()
	const file = "apps/web/Inbox.tsx"
	const decision = `{"cells":[{"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"},
  {"component":"apps/web-old","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
  {"component":"apps/skip","part":"IMPORT_PART_INTERFACE","timing":"TIMING_SKIP"},
  {"component":"apps/web","part":"IMPORT_PART_TESTS","timing":"TIMING_SKIP"}]}`
	record := &link.RecordMocksRequest{Commit: strings.Repeat("a", 40), Screens: []*link.MockScreenRecord{{Id: "inbox", Name: "Inbox", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "mock/inbox.html"}}, Components: []*link.MockComponentRecord{{Id: "panel", Name: "Panel", SourcePath: file, ScreenIds: []string{"inbox"}}}}
	record.Screens[0].States = []*link.MockStateRecord{{Name: "empty", Path: "mock/empty.html"}}
	raw, err := proto.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target)
VALUES ('work','repo','folder','machine','lead','Work','Goal','work','topic','main'),
 ('next','repo','folder','machine','another','Next','Goal','work','next','main'),
 ('import','repo','folder','machine','importer','Import','Goal','import','import','main');
UPDATE projects SET import_extras='`+decision+`' WHERE id='import';
INSERT INTO import_discovery(project_id,part,screen_paths) VALUES('import','architecture','["apps/web/Inbox.tsx","apps/web/Toolbar.tsx","apps/web-old/Inbox.tsx","apps/skip/Inbox.tsx"]');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision)
VALUES ('lead','work','machine','Lead','codex',1,'working',true,'start','run',1,1,1,1,1);
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('lead',1,1,transaction_timestamp(),1,'user','Work.');`); err != nil {
			return err
		}
		if why, err := importscope.BeforeEdit(ctx, tx, "work", []string{"./" + file}); err != nil || why == "" {
			t.Fatal("missing preview permitted", why, err)
		}
		if why, err := importscope.BeforeEdit(ctx, tx, "work", []string{"apps/web-old/Inbox.tsx", "apps/skip/Inbox.tsx"}); err != nil || why != "" {
			t.Fatal(why, err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO mockup_revisions(scope,revision,agent_id,machine_id,checkout_path,record) VALUES('project:work',1,'lead','machine','checkout',$1)`, raw)
		return err
	}); err != nil {
		t.Fatalf("write %#v", err)
	}
	key := previewAttempt{"lead", 1, 1}
	req := &link.ReadDesignRecordRequest{Kind: "preview", ScreenId: proto.String("inbox"), Screenshot: true}
	work := target{projectID: "work", repositoryID: "repo"}
	save := func(k previewAttempt, image []byte) {
		t.Helper()
		if err := saveOriginal(ctx, db, k, work, req, record, image); err != nil {
			t.Fatal(err)
		}
	}
	check := func(project string, blocked bool) {
		t.Helper()
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			why, err := importscope.BeforeEdit(ctx, tx, project, []string{file})
			if (why != "") != blocked {
				t.Fatalf("blocked=%v: %q", blocked, why)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	// An import without the architecture map does not know its screens. Then every file that can draw
	// one waits for its original, and a verified map without screens asks for none.
	why := func(tx *store.Tx, file string) string {
		t.Helper()
		why, err := importscope.BeforeEdit(ctx, tx, "work", []string{file})
		if err != nil {
			t.Fatal(err)
		}
		return why
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE kept AS SELECT * FROM import_discovery"); err != nil {
			return err
		}
		for _, tc := range []struct {
			name, sql string
			known     bool
		}{
			{"no map", "DELETE FROM import_discovery", false},
			{"a waived map", "INSERT INTO import_discovery(project_id,part,state,waived) VALUES('import','architecture','failed',true)", false},
			{"a partial map", "UPDATE import_discovery SET state='partial',waived=false", false},
			{"a verified map", "UPDATE import_discovery SET state='mapped'", true},
			{"a reused map", "UPDATE import_discovery SET state='reused'", true},
		} {
			if _, err := tx.Exec(ctx, tc.sql); err != nil {
				return err
			}
			for _, file := range []string{"apps/web/Settings.tsx", "apps/web/Page.vue", "apps/web/index.html", "apps/web/pages/home.js", "apps/web/app/orders/page.js"} {
				if refused := why(tx, file); (refused == "") != tc.known {
					t.Errorf("With %s, the edit of %s gets %q.", tc.name, file, refused)
				}
			}
			for _, file := range []string{"apps/web/api.go", "apps/web/lib/api.js", "apps/web/Settings.test.tsx", "apps/web-old/Settings.tsx", "apps/skip/Settings.tsx"} {
				if refused := why(tx, file); refused != "" {
					t.Errorf("With %s, the edit of %s gets %q.", tc.name, file, refused)
				}
			}
		}
		// The snapshot at the starting commit knows the screens too. A path that it covers and lacks is a
		// new file. Without a complete snapshot of that commit, nothing says that a file is new.
		if _, err := tx.Exec(ctx, "DELETE FROM import_discovery; UPDATE projects SET import_start_commit='start' WHERE id='import'"); err != nil {
			return err
		}
		const fresh, screen, page = "apps/web/BrandNew.tsx", "apps/web/app/orders/page.js", "apps/web/Settings.tsx"
		snapshot := func(head string, files []byte) string {
			data, err := protojson.Marshal(&web.RepositoryInventory{Head: head, ScreenSources: files})
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
		for _, tc := range []struct {
			name, inventory string
			refused         []string
		}{
			{"a snapshot", snapshot("start", importpaths.Fingerprints([]string{screen, page})), []string{screen, page}},
			{"a snapshot without screens", snapshot("start", []byte{}), nil},
			{"a snapshot that lacks its screen files", snapshot("start", nil), []string{fresh, screen, page}},
			{"a snapshot of another commit", snapshot("other", []byte{}), []string{fresh, screen, page}},
			{"an unreadable snapshot", `{`, []string{fresh, screen, page}},
			{"no snapshot", ``, []string{fresh, screen, page}},
		} {
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_extras_inventory=$1 WHERE id='import'", tc.inventory); err != nil {
				return err
			}
			for _, file := range []string{fresh, screen, page} {
				if refused := why(tx, file); (refused != "") != slices.Contains(tc.refused, file) {
					t.Errorf("With %s, the edit of %s gets %q.", tc.name, file, refused)
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET import_extras_inventory='',import_start_commit=NULL WHERE id='import';
INSERT INTO import_discovery SELECT * FROM kept; DROP TABLE kept`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	save(previewAttempt{"lead", 1, 2}, []byte("stale"))
	check("work", true)
	req.Clicks = []string{"button"}
	save(key, []byte("after a click"))
	check("work", true)
	req.Clicks = nil
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$1 WHERE id='import'", strings.Replace(decision, "TIMING_AS_YOU_GO", "TIMING_SKIP", 1))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	save(key, []byte("disabled"))
	check("work", false)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$1 WHERE id='import'", decision)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("work", true)
	save(key, []byte("original"))
	check("work", true)
	req.State = proto.String("empty")
	save(key, []byte("empty"))
	req.State = nil
	check("work", false)
	save(key, []byte("replacement"))
	check("next", false)
	read := func(project, wantImage, wantFile, wantCommit string) {
		t.Helper()
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			reply, err := readOriginal(ctx, tx, target{projectID: project, repositoryID: "repo"}, &link.ReadDesignRecordRequest{Kind: "original", ScreenId: req.ScreenId, State: req.State})
			if err != nil {
				return err
			}
			got := reply.GetReadDesignRecord()
			if string(got.GetScreenshotJpeg()) != wantImage || !strings.Contains(got.GetFragment(), wantFile) || !strings.Contains(got.GetFragment(), wantCommit) {
				t.Fatal("lost original", reply)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	firstCommit := record.Commit
	read("next", "original", file, firstCommit)

	// The second project adds a toolbar. Its empty state looks identical.
	// Its worker must be able to claim the file once both previews succeed.
	const added = "apps/web/Toolbar.tsx"
	work.projectID = "next"
	key = previewAttempt{"another", 1, 1}
	record.Commit = strings.Repeat("b", 40)
	record.Components = append(record.Components, &link.MockComponentRecord{Id: "toolbar", Name: "Toolbar", SourcePath: added, ScreenIds: []string{"inbox"}})
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
VALUES ('another','next','machine','Lead','codex',1,'working',true,'start2','run2',1,1,1,1,1,'lead',NULL,NULL),
       ('builder','next','machine','Builder','codex',3,'idle',false,'start3','run3',NULL,1,1,1,1,'builder','another','Edit toolbar');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('another',1,1,transaction_timestamp(),1,'user','Work.'), ('builder',1,1,transaction_timestamp(),1,'user','Build.');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('s','next','repo',1,'Toolbar','Edit the toolbar.',1,'build',1,1,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner)
 VALUES ('edit','next','s',1,'Toolbar','Edit it.',1,$1,$2,'',1,'queued',false)`, []string{added}, []string{}); err != nil {
			return err
		}
		_, err := saveMocks(ctx, tx, caller{target: work, place: place{"machine", "checkout", "another"}}, record, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	b := board.New(db, nil, nil)
	b.SetTaskExtras(nil, importscope.BeforeEdit)
	claim := func(want string) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := b.ClaimTask(ctx, tx, "builder", &link.ClaimTaskRequest{TaskId: proto.String("edit")})
			if want == "" {
				return err
			}
			var refusal *board.Refusal
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), added) || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected claim blocked on %q, got %v", want, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	claim(`state ""`)
	save(key, []byte("with toolbar"))
	claim(`state "empty"`)
	req.State = proto.String("empty")
	save(key, []byte("empty"))
	claim("")
	read("next", "empty", added, record.Commit)
	read("work", "empty", file, firstCommit)
	req.State = nil
	save(key, []byte("after edit"))
	read("next", "with toolbar", added, record.Commit)
	read("work", "original", file, firstCommit)

	// A different page under the same name needs its own capture, even
	// when it maps the same product files.
	record.Screens[0].Path = "mock/other.html"
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := saveMocks(ctx, tx, caller{target: work, place: place{"machine", "checkout", "another"}}, record, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	key.revision++
	check("next", true)
	save(key, []byte("other page"))
	check("next", false)
	read("next", "other page", added, record.Commit)
	read("work", "original", file, firstCommit)
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var images int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_screen_captures WHERE import_id='import'").Scan(&images); err != nil {
			return err
		}
		if images != 4 {
			t.Fatalf("got %d images, want three pages and one shared empty state", images)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// A completed import stays live. Its captures belong to that decision
	// until a new import saves its own grid.
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_status=2 WHERE id='import';
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target)
VALUES ('newer','repo','folder','machine','new-lead','Import again','Goal','import','again','main')`); err != nil {
			return err
		}
		if d, err := importscope.ForWork(ctx, tx, "work"); err != nil || d.Import != "import" {
			t.Fatal("undecided successor replaced the saved grid", d, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_extras='{"cells":[
 {"component":"apps/web","part":"IMPORT_PART_TESTS","timing":2},
 {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":2}]}' WHERE id='newer'`); err != nil {
			return err
		}
		if d, err := importscope.ForWork(ctx, tx, "work"); err != nil || d.Import != "newer" || !d.TestComponents()["apps/web"] {
			t.Fatal("wrong import after a second decision", d, err)
		}
		reply, err := readOriginal(ctx, tx, work, &link.ReadDesignRecordRequest{Kind: "original", ScreenId: req.ScreenId})
		if err != nil || reply.GetRefusal().GetKind() != link.ToolRefusalKind_TOOL_REFUSAL_KIND_MOCK_PATH_MISSING {
			t.Fatal("the newer import reused an earlier original", reply, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check("work", true)
}
