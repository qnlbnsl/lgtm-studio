package mockups

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestStoredMockupRevisionsAndRepositoryUses(t *testing.T) {
	db := migrated.NewStore(t, "mockup_check", projects.Migrations(), Migrations())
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
}
