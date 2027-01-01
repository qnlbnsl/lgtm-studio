package board

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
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

func TestRefreshOfLeadComponentKeepsIndependentReview(t *testing.T) {
	for name, makeFixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			f := makeFixture(t)
			login, cart := f.plan(lead, "Login"), f.plan(lead, "Cart")
			f.write("refresh lead-owned Cart", func(ctx context.Context, tx *store.Tx) error {
				exec := func(sql string, args ...any) {
					t.Helper()
					if _, err := tx.Exec(ctx, sql, args...); err != nil {
						t.Fatal(err)
					}
				}
				exec(progressItems + `
 CREATE TABLE mockup_revisions(scope text,revision integer,record bytea);
 UPDATE projects SET import_start_commit='start',import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='p1';
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 INSERT INTO ui_items(repository_id,cell,item_key,screen_ids,inventory_team,source_path,component_name,route) VALUES
 ('r1','web','master','','','web/kit.ts','Cart',''),
 ('r1','web','login','login,sign-in','login','web/routes.ts','','/login'),
 ('r1','web','cart','cart','cart','web/routes.ts','','/cart');
 DELETE FROM end_result_statements WHERE project_id='p1'`)
				exec("UPDATE ui_items SET capture=$1,checked=true,placement_ok=true,interaction_ok=true,visual_ok=true,valid_digest=$2", []byte(`{"script":{"route":"/login"}}`), make([]byte, 32))
				record := &link.RecordMocksRequest{Screens: []*link.MockScreenRecord{{Id: "cart", Path: "cart.html"}, {Id: "login", Path: "login.html"}, {Id: "sign-in", Path: "sign-in.html"}}, Components: []*link.MockComponentRecord{{Id: "cart-demo", SourcePath: "web/kit.ts", Name: "Cart", ScreenIds: []string{"cart"}}}}
				save := func() {
					raw, err := proto.Marshal(record)
					if err != nil {
						t.Fatal(err)
					}
					exec("DELETE FROM mockup_revisions")
					exec("INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", raw)
				}
				save()
				for i, sp := range []struct{ id, name string }{{login.SprintId, "login"}, {cart.SprintId, "cart"}} {
					goal := "- [screen:" + sp.name + "] Verify the screen."
					screens := sp.name
					if sp.name == "login" {
						screens += ",sign-in"
						goal += "\n- [screen:sign-in] Verify sign in."
					}
					exec("INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,'p1',$2,$1,$3)", sp.name, i+1, []string{sp.id})
					exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", sp.id, "Screens: "+screens+"\nScreen path: * = web")
					exec("INSERT INTO end_result_statements(project_id,number,text,exclusion,revision,proposed,pending,failure_prevented,owner_work,can_defer) SELECT project_id,number,$2,false,1,false,false,'','',false FROM sprints WHERE id=$1", sp.id, goal)
					checks := acceptance.Checks("sprint/"+sp.id, goal, "")
					for _, c := range checks {
						c.State = "verified"
						c.VerifierAgentId = "reviewer"
						c.Evidence = "Checked this screen."
					}
					saved, err := json.Marshal(checks)
					if err != nil {
						return err
					}
					digest, err := importSnapshot(ctx, tx, "p1", sp.id, checks, "")
					if err != nil {
						return err
					}
					exec("UPDATE sprints SET phase_id='done',goal=$2,accepted_sha256=$3,acceptance_result=$4 WHERE id=$1", sp.id, goal, digest[:], string(saved))
				}
				exec("UPDATE projects SET import_checked_commit='next' WHERE id='p1'")
				exec("UPDATE ui_items SET source_commit='next' WHERE item_key='master'")
				check := func(want string) {
					t.Helper()
					// Compare the scoped evidence here. The runner makes the actual
					// candidate decision after the combined drawing is saved.
					var got string
					for _, id := range []string{login.SprintId, cart.SprintId} {
						var goal string
						var digest []byte
						if err := tx.QueryRow(ctx, "SELECT goal,accepted_sha256 FROM sprints WHERE id=$1", id).Scan(&goal, &digest); err != nil {
							t.Fatal(err)
						}
						current, err := importSnapshot(ctx, tx, "p1", id, acceptance.Checks("sprint/"+id, goal, ""), "")
						if err != nil {
							t.Fatal(err)
						}
						if !slices.Equal(current[:], digest) {
							got = id
							break
						}
					}
					if got != want {
						t.Fatalf("got %s, want %s", got, want)
					}
				}
				check(login.SprintId)
				exec("UPDATE ui_items SET verified_through='next' WHERE item_key='login'")
				check(cart.SprintId)
				exec("UPDATE ui_items SET capture=$1 WHERE item_key='login'", []byte(`{"script":{"route":"/login","instances":[{"key":"master"}]}}`))
				check(login.SprintId)
				exec("UPDATE ui_items SET capture=$1 WHERE item_key='login'", []byte(`{"script":{"route":"/login"}}`))
				record.Components[0].ScreenIds = nil
				save()
				check(login.SprintId)

				exec("CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text)")
				design, err := proto.Marshal(&link.RecordDesignRequest{File: "design.fig", Commit: "next"})
				if err != nil {
					return err
				}
				exec("INSERT INTO design_file_revisions VALUES('r1',1,$1,$2,'design.fig')", design, make([]byte, 32))
				exec("UPDATE ui_items SET design_path='design.fig',node_id=item_key,snapshot='checked'")
				acceptBoth := func() {
					t.Helper()
					for _, id := range []string{login.SprintId, cart.SprintId} {
						var goal string
						if err := tx.QueryRow(ctx, "SELECT goal FROM sprints WHERE id=$1", id).Scan(&goal); err != nil {
							t.Fatal(err)
						}
						digest, err := importSnapshot(ctx, tx, "p1", id, acceptance.Checks("sprint/"+id, goal, ""), "")
						if err != nil {
							t.Fatal(err)
						}
						exec("UPDATE sprints SET accepted_sha256=$2 WHERE id=$1", id, digest[:])
					}
				}
				// A screen in the record alone does not assign its component to a reviewer.
				record.Screens = append(record.Screens, &link.MockScreenRecord{Id: "orphan", Path: "orphan.html"})
				record.Components[0].ScreenIds = []string{"orphan"}
				save()
				exec("UPDATE ui_items SET source_commit='start' WHERE item_key='master'")
				exec("UPDATE ui_items SET verified_through='next',capture=$1 WHERE item_key='cart'", []byte(`{"script":{"route":"/cart"}}`))
				acceptBoth()
				check("")
				exec("UPDATE ui_items SET source_commit='next' WHERE item_key='master'")
				check(login.SprintId)

				// A check made at the current commit and a check carried across
				// a map-only change describe exactly the same screen.
				record.Screens = record.Screens[:3]
				record.Components[0].ScreenIds = []string{"cart"}
				save()
				exec("UPDATE ui_items SET verified_through='',source_commit='next'")
				acceptBoth()
				check("")
				// A check is a separate delivery requirement. Completing it
				// must not rewrite an otherwise unchanged review declaration.
				exec("UPDATE ui_items SET checked=false,valid_digest=NULL WHERE item_key='login'")
				check("")
				exec("UPDATE ui_items SET checked=true,valid_digest=$1 WHERE item_key='login'", make([]byte, 32))
				check("")
				exec("UPDATE projects SET import_checked_commit='map' WHERE id='p1'")
				exec("UPDATE ui_items SET verified_through='map'")
				check("")
				return nil
			})
		})
	}
}
