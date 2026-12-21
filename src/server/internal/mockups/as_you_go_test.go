package mockups

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestOriginalScreen(t *testing.T) {
	checkOriginalScreen(t, migrated.NewStore(t, "original_screen", projects.Migrations(), agents.Migrations(), Migrations()))
}
func TestSQLiteOriginalScreen(t *testing.T) {
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	checkOriginalScreen(t, db)
}
func checkOriginalScreen(t *testing.T, db *store.Store) {
	ctx := t.Context()
	const file = "apps/web/Inbox.tsx"
	record := &link.RecordMocksRequest{Commit: strings.Repeat("a", 40), Screens: []*link.MockScreenRecord{{Id: "inbox", Name: "Inbox", Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "mock/inbox.html"}}, Components: []*link.MockComponentRecord{{Id: "panel", Name: "Panel", SourcePath: file, ScreenIds: []string{"inbox"}}}}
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
UPDATE projects SET import_screens_as_you_go=true,import_extras='{"path":"PATH_AS_YOU_GO","cells":[{"component":"apps/web","part":"IMPORT_PART_INTERFACE"}]}' WHERE id='import';
INSERT INTO import_discovery(project_id,part,screen_paths) VALUES('import','architecture','["apps/web/Inbox.tsx","apps/web-old/Inbox.tsx"]');
INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision)
VALUES ('lead','work','machine','Lead','codex',1,'working',true,'start','run',1,1,1,1,1);
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
VALUES ('lead',1,1,transaction_timestamp(),1,'user','Work.');`); err != nil {
			return err
		}
		if why, err := importscope.BeforeEdit(ctx, tx, "work", []string{"./" + file}); err != nil || why == "" {
			t.Fatal("missing preview permitted", why, err)
		}
		if why, err := importscope.BeforeEdit(ctx, tx, "work", []string{"apps/web-old/Inbox.tsx"}); err != nil || why != "" {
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
	save(previewAttempt{"lead", 1, 2}, []byte("stale"))
	check("work", true)
	req.Clicks = []string{"button"}
	save(key, []byte("after a click"))
	check("work", true)
	req.Clicks = nil
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_screens_as_you_go=false WHERE id='import'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	save(key, []byte("disabled"))
	check("work", false)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_screens_as_you_go=true WHERE id='import'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check("work", true)
	save(key, []byte("original"))
	check("work", false)
	save(key, []byte("replacement"))
	check("next", false)
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		reply, err := readOriginal(ctx, tx, target{projectID: "next", repositoryID: "repo"}, &link.ReadDesignRecordRequest{Kind: "original", ScreenId: req.ScreenId})
		if err != nil {
			return err
		}
		got := reply.GetReadDesignRecord()
		if string(got.GetScreenshotJpeg()) != "original" || !strings.Contains(got.GetFragment(), file) {
			t.Fatal("lost original", reply)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
