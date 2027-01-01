package board

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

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
		if _, err := tx.Exec(ctx, progressItems+`
 INSERT INTO ui_items(repository_id,cell,item_key,inventory_project,inventory_team,source_commit,node_id,capture,checked) VALUES('r1','shop','cart','p1','team','first','1:2','capture',true),('r1','account','login','p1','','first','1:3','capture',true),('r1','shop','old','earlier','','first','1:4','capture',true);`); err != nil {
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
		reopened, err := releaseInterface(ctx, tx, "p1", changed, nil)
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

func TestRefreshKeepsOtherSprintInSameCell(t *testing.T) {
	for name, makeFixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			f := makeFixture(t)
			cart, login := f.plan(lead, "Cart"), f.plan(lead, "Login")
			f.write("refresh the cart alone", func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, progressItems+`
 INSERT INTO ui_items(repository_id,cell,item_key,screen_ids,inventory_team,source_path,node_id,capture,checked) VALUES
 ('r1','shop','cart','cart','cart','shop/router.ts','1:1','cart-before',true),
 ('r1','shop','login','login','login','shop/router.ts','1:2','login-before',true),
 ('r1','admin','reports','reports','login','admin/router.ts','1:3','reports-before',true);
 UPDATE ui_items SET verified_through='second' WHERE item_key IN ('login','reports');
 UPDATE ui_items SET placement_ok=true,interaction_ok=true,visual_ok=true,valid_digest='digest';
 UPDATE sprints SET phase_id='done',goal='- [screens:1] Record the screens.' WHERE project_id='p1'`); err != nil {
					return err
				}
				for index, sp := range []struct{ id, screen string }{{cart.SprintId, "cart"}, {login.SprintId, "login"}} {
					if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,'p1',$2,$1,$3)", sp.screen, index+1, []string{sp.id}); err != nil {
						return err
					}
					inventory := "Screens: cart\nScreen path: cart = shop"
					if sp.id == login.SprintId {
						inventory = "Screens: login,reports\nScreen path: login = shop\nScreen path: reports = admin"
					}
					if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", sp.id, inventory); err != nil {
						return err
					}
				}
				changed := []*web.ImportExtraChoice{{Component: "shop", Part: web.ImportPart_IMPORT_PART_INTERFACE}}
				reopened, err := releaseInterface(ctx, tx, "p1", changed, &link.ImportRemainder{UnaffectedUiKeys: []string{"login", "reports"}, Revision: "second"})
				if err != nil {
					return err
				}
				if !slices.Equal(reopened, []string{cart.SprintId}) {
					t.Fatalf("refreshing the cart reopened %v, want just %s", reopened, cart.SprintId)
				}
				// A second refresh can arrive before the first capture passes.
				if _, err := tx.Exec(ctx, "UPDATE ui_items SET source_commit='second',capture=$1 WHERE item_key='cart'", []byte("pending")); err != nil {
					return err
				}
				if _, err := releaseInterface(ctx, tx, "p1", changed, &link.ImportRemainder{UnaffectedUiKeys: []string{"login", "reports"}, Revision: "second"}); err != nil {
					return err
				}
				for _, key := range []string{"cart", "login"} {
					var source, node string
					var checked, priorChecked bool
					var active, prior, digest []byte
					var origin, through string
					if err := tx.QueryRow(ctx, "SELECT source_commit,node_id,checked,capture,prior_capture,prior_checked,prior_source_commit,prior_digest,verified_through FROM ui_items WHERE item_key=$1", key).Scan(&source, &node, &checked, &active, &prior, &priorChecked, &origin, &digest, &through); err != nil {
						return err
					}
					if key == "cart" && (source != "" || node != "1:1" || checked || active != nil || string(prior) != "cart-before" || !priorChecked || origin != "start" || string(digest) != "digest") {
						t.Fatal("cart evidence was counted or its comparison baseline was lost")
					}
					if key == "login" && (source != "start" || through != "second" || node != "1:2" || !checked || string(active) != "login-before" || prior != nil || priorChecked) {
						t.Fatal("login lost its evidence")
					}
				}
				return nil
			})
		})
	}
}

func TestRefreshFollowsDeclaredComponents(t *testing.T) {
	for name, makeFixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			f := makeFixture(t)
			cart := f.plan(lead, "Cart")
			demos := f.plan(lead, "Demos")
			mixed := f.plan(lead, "Screens with demos")
			unknown := f.plan(lead, "Unknown demo")
			retained := f.plan(lead, "Unchanged demo")
			f.write("follow another team's component", func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, progressItems+`
 CREATE TABLE mockup_revisions(scope text, revision integer,record bytea);
 INSERT INTO ui_items(repository_id,cell,item_key,screen_ids,inventory_team,source_path,component_name,route) VALUES
 ('r1','shop','cart','','cart','shop/kit.ts','Cart',''),
 ('r1','shop','cart-empty','','cart','shop/kit.ts','Cart',''),
 ('r1','shop','login','','login','shop/kit.ts','Login',''),
 ('r1','account','screen','login','login','account/router.ts','','/login');
 UPDATE sprints SET phase_id='done',goal='- [components:standalone] Record demos.' WHERE project_id='p1'`); err != nil {
					return err
				}
				record, err := proto.Marshal(&link.RecordMocksRequest{Components: []*link.MockComponentRecord{{Id: "cart-demo", Name: "Cart", SourcePath: "shop/kit.ts"}, {Id: "login-demo", Name: "Login", SourcePath: "shop/kit.ts"}}})
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", record); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES('cart','p1',1,'Cart',$1),('login','p1',2,'Login',$2)", []string{cart.SprintId}, []string{demos.SprintId, mixed.SprintId, unknown.SprintId, retained.SprintId}); err != nil {
					return err
				}
				for id, inventory := range map[string]string{cart.SprintId: "Components: cart-demo", demos.SprintId: "Components: login-demo, cart-demo", mixed.SprintId: "Screens: login\nScreen path: login = account\nComponents: cart-demo", unknown.SprintId: "Components: missing", retained.SprintId: "Components: login-demo"} {
					if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", id, inventory); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, "UPDATE sprints SET goal=goal || ' [screen:login] Check login.' WHERE id=$1", mixed.SprintId); err != nil {
					return err
				}
				got, err := releaseInterface(ctx, tx, "p1", []*web.ImportExtraChoice{{Component: "shop", Part: web.ImportPart_IMPORT_PART_INTERFACE}}, &link.ImportRemainder{Revision: "second", UnaffectedUiKeys: []string{"login", "cart-empty", "screen"}})
				if err != nil {
					return err
				}
				if want := []string{cart.SprintId, demos.SprintId, mixed.SprintId, unknown.SprintId}; !slices.Equal(got, want) {
					t.Fatalf("reopened %v, want %v", got, want)
				}
				return nil
			})
		})
	}
}
