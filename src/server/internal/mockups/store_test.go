package mockups

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestStoredMockupRevisionsAndRepositoryUses(t *testing.T) {
	t.Parallel()
	checkRevisionsAndUses(t, migrated.NewStore(t, "mockup_check", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteStoredMockupRevisionsAndRepositoryUses(t *testing.T) {
	t.Parallel()
	checkRevisionsAndUses(t, migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func checkRevisionsAndUses(t *testing.T, db *store.Store) {
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Repo', 'main', true)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ('project', 'repo', 'folder', 'machine', 'lead', 'Project', 'Goal')")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	req := &linkv1.RecordMocksRequest{
		Commit:  "0123456789abcdef0123456789abcdef01234567",
		Screens: []*linkv1.MockScreenRecord{{Id: "home", Name: "Home", Kind: linkv1.ScreenKind_SCREEN_KIND_PHONE, Path: "home.html"}},
	}
	save := func(tgt target, object string) *linkv1.RecordMocksResult {
		t.Helper()
		var result *linkv1.RecordMocksResult
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			c := caller{target: tgt, place: place{machine: "machine", agent: "lead", checkout: "/checkout"}}
			result, err = saveMocks(ctx, tx, c, req, map[string]string{"home.html": object})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	repository, project := target{repositoryID: "repo"}, target{projectID: "project"}
	save(repository, "main")
	save(project, "first")
	if result := save(project, "second"); result.GetRevision() != 2 || len(result.GetChangedScreens()) != 1 {
		t.Fatalf("second record = %v", result)
	}
	err = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		m, err := readMocks(ctx, tx, project)
		if err != nil {
			return err
		}
		screen := m.GetScreens()[0]
		if screen.GetRev() != 2 || screen.GetStatus() != webv1.MockStatus_MOCK_STATUS_CHANGED ||
			len(m.GetChanges()) != 1 || m.Changes[0].GetFromRev() != 1 || m.Changes[0].GetSeen() {
			t.Errorf("unexpected project mockups: %v", m)
		}
		r, err := selectMock(ctx, tx, project.key(), "home", 1)
		if err != nil {
			return err
		}
		if r.number != 1 {
			t.Errorf("historical frame points to record %d", r.number)
		}
		main, err := readMocks(ctx, tx, repository)
		if err != nil {
			return err
		}
		if len(main.GetUses()) != 1 || len(main.Uses[0].GetProjectIds()) != 1 || main.Uses[0].ProjectIds[0] != "project" {
			t.Errorf("unexpected uses of the main design: %v", main.GetUses())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// An unfinished import still changes its screens. A finished one does not.
	for _, status := range []webv1.ImportStatus{webv1.ImportStatus_IMPORT_STATUS_PARTIAL, webv1.ImportStatus_IMPORT_STATUS_COMPLETE} {
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE projects SET kind='import',merge_target='main',branch='import',import_request_id='request',import_status=$1 WHERE id='project'", int32(status))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			main, err := readMocks(ctx, tx, repository)
			if err == nil && (len(main.GetUses()) == 0) != (status == webv1.ImportStatus_IMPORT_STATUS_COMPLETE) {
				t.Errorf("the uses of an import with status %v are %v", status, main.GetUses())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}

	// A new change needs its own design approval, even when its first record repeats an earlier design.
	approve := func(revision int, newChange bool) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `
UPDATE mockup_revisions SET approved_at = transaction_timestamp() WHERE scope = $1 AND revision = $2`, project.key(), revision); err != nil {
				return err
			}
			if !newChange {
				return nil
			}
			_, err := tx.Exec(ctx, `
INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256, end_result_agreed,
    screens_change, screen_change_after_mockup_revision)
VALUES ('project', 'repo', 'design', $1, true, true, $2)`, make([]byte, 32), revision)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	checkApproval := func(want bool) {
		t.Helper()
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			latest, err := selectMock(ctx, tx, project.key(), "", 0)
			if err == nil && (latest.approved != nil) != want {
				t.Errorf("The approval of revision %d is %v, want approved %t.", latest.number, latest.approved, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	approve(2, true)
	save(project, "second")
	checkApproval(false)
	approve(3, false)
	save(project, "second")
	checkApproval(true)

	// The screen still resolves to the same blob. Its relative stylesheet is read at the new commit.
	req.Commit = "1123456789abcdef0123456789abcdef01234567"
	if result := save(project, "second"); len(result.GetChangedScreens()) != 0 {
		t.Fatalf("The stylesheet-only commit changed the screen revisions: %v.", result)
	}
	checkApproval(false)

	approve(5, false)
	req.Note = "Review the spacing."
	save(project, "second")
	checkApproval(false)
}

func TestImportComponentLinks(t *testing.T) {
	t.Parallel()
	checkImportComponentLinks(t, migrated.NewStore(t, "import_links", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteImportComponentLinks(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	checkImportComponentLinks(t, db)
}

func checkImportComponentLinks(t *testing.T, db *store.Store) {
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES ('p','r','folder','machine','lead','Project','Goal')`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('s','p','r',1,'Demos','- [components:linked] Demos.',1,'collect',1,1,$1,'',$2),
 ('t','p','r',2,'Pages','- [screens:2] Both pages.
- [screen:settings] Settings.',1,'collect',1,2,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
			return err
		}
		c := &linkv1.MockComponentRecord{Id: "back", SourcePath: "back.tsx", DemoPath: "demo.html"}
		record := &linkv1.RecordMocksRequest{Components: []*linkv1.MockComponentRecord{c}, Screens: []*linkv1.MockScreenRecord{{Id: "home"}, {Id: "settings"}}}
		check := func(want string) {
			t.Helper()
			reason, err := importLinks(ctx, tx, "p", record)
			if err != nil || (want == "" && reason != "") || !strings.Contains(reason, want) {
				t.Fatalf("wanted %q, got %q, %v", want, reason, err)
			}
		}
		check("") // A normal project does not opt in with a sprint tag.
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='import' WHERE id='p'"); err != nil {
			return err
		}
		check("back")
		record.Screens[1].Id = "other"
		check("") // The combined record is still being built.
		c.DemoPath = ""
		check("separate interactive demo")
		c.DemoPath = "demo.html"
		record.Screens[1].Id = "settings"
		c.ScreenIds = []string{"home"}
		check("settings")
		c.ScreenIds = append(c.ScreenIds, "settings")
		check("")
		if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('u','p','r',3,'Kit','- [components:standalone] Library.',1,'collect',1,3,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ('u',1,'inventory','Components: field',false)`); err != nil {
			return err
		}
		field := &linkv1.MockComponentRecord{Id: "field", SourcePath: "kit/field.tsx", DemoPath: "sample/field.html"}
		record.Components = append(record.Components, field)
		check("")
		field.DemoPath = field.SourcePath
		check("separate interactive demo")
		field.DemoPath = "sample/field.html"
		c.ScreenIds = nil
		check("back") // Only the assigned standalone component may omit its links.
		if _, err := tx.Exec(ctx, "DELETE FROM sprints WHERE id IN ('s','t')"); err != nil {
			return err
		}
		record.Screens = nil
		record.Components = record.Components[1:]
		check("")
		field.SourcePath = ""
		check("separate interactive demo")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
