package board

import (
	"context"
	"slices"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRefreshReleasesInterfaceEvidence(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testRefreshReleasesInterfaceEvidence(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testRefreshReleasesInterfaceEvidence(t, newFixture(t)) })
}

func testRefreshReleasesInterfaceEvidence(t *testing.T, f *fixture) {
	owned, mapped, other, guide := f.plan(lead, "Shop screens"), f.plan(lead, "Shared pages"), f.plan(lead, "Account screens"), f.plan(lead, "Guide")
	f.write("refresh one of two drawn cells", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE ui_items(repository_id text,cell text,item_key text,inventory_project text,inventory_team text,source_commit text,node_id text,capture text,checked boolean);
 INSERT INTO ui_items VALUES('r1','shop','cart','p1','team','first','1:2','capture',true),('r1','account','login','p1','','first','1:3','capture',true),('r1','shop','old','earlier','','first','1:4','capture',true);`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES('team','p1',9,'Shop',$1)", []string{owned.SprintId}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done',goal='- [screens:1] Record the screens.' WHERE project_id='p1' AND id<>$1", guide.SprintId); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done' WHERE id=$1", guide.SprintId); err != nil {
			return err
		}
		for id, inventory := range map[string]string{mapped.SprintId: "Screens: cart\nScreen path: * = shop", other.SprintId: "Screens: login\nScreen path: * = account"} {
			if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", id, inventory); err != nil {
				return err
			}
		}
		const kind = web.ImportPart_IMPORT_PART_INTERFACE
		shop, account := &web.ImportExtraChoice{Component: "shop", Part: kind}, &web.ImportExtraChoice{Component: "account", Part: kind}
		changed := changedCells(&link.ImportRemainder{Cells: []*web.ImportExtraChoice{shop, account}, UnaffectedCells: []*web.ImportExtraChoice{account}})
		reopened, err := releaseInterface(ctx, tx, "p1", changed)
		if err != nil {
			return err
		}
		if want := []string{owned.SprintId, mapped.SprintId}; !slices.Equal(reopened, want) {
			t.Fatalf("reopened %v, want %v", reopened, want)
		}
		for key, kept := range map[string]bool{"cart": false, "login": true, "old": true} {
			var node, commit string
			var captured, checked bool
			if err := tx.QueryRow(ctx, "SELECT node_id,source_commit,capture IS NOT NULL,checked FROM ui_items WHERE item_key=$1", key).Scan(&node, &commit, &captured, &checked); err != nil {
				return err
			}
			if node == "" || (commit != "") != kept || captured != kept || checked != kept {
				t.Fatalf("%s: node %q, commit %q, captured %v, checked %v", key, node, commit, captured, checked)
			}
		}
		return nil
	})
}
