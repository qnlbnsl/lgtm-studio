package mockups

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestUIRecordsSQLite(t *testing.T) {
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	checkUIRecords(t, db)
}

func TestUIRecordsPostgres(t *testing.T) {
	checkUIRecords(t, migrated.NewStore(t, "ui_import", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func checkUIRecords(t *testing.T, db *store.Store) {
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
			return err
		}
		items := []*link.UiItem{{Key: "k", SourcePath: "web/button.ts", Name: "Button", State: "Enabled"}, {Key: "s", SourcePath: "web/router.ts", Route: "/", State: "Home"}}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", items, nil); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "team", "commit", items, nil); err == nil || !strings.Contains(err.Error(), "Import lead") {
			t.Fatal("a team took a lead declaration", err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES ('team-a','p',1,'A',$1)", []string{"sprint"}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET inventory_team='team-a'"); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "team-b", "commit", items, nil); err == nil || !strings.Contains(err.Error(), "team-a") {
			t.Fatal("missing owner", err)
		}
		if items[0].NodeId != "" {
			t.Error("inventory marked drawn")
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET node_id='1:2' WHERE item_key='k'"); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", items, nil); err != nil {
			return err
		}
		if items[0].NodeId != "1:2" {
			t.Error("inventory erased prior drawing")
		}
		if err := checkUIRules(t, ctx, tx); err != nil {
			return err
		}
		if err := checkUINoisyPages(t, ctx, tx); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", []*link.UiItem{{Key: "new", SourcePath: "web/router.ts", Route: "/", State: "New"}}, nil); err != nil {
			return err
		}
		var retired, retiredBy string
		if err := tx.QueryRow(ctx, "SELECT inventory_project,retired_project FROM ui_items WHERE item_key='s' AND node_id='1:3'").Scan(&retired, &retiredBy); err != nil || retired != "" || retiredBy != "p" {
			t.Fatal("a vanished state must retain its node without progress credit", retired, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO ui_flows(repository_id,screen_key,instance_id,destination_key) VALUES ('r','s','old','s')"); err != nil {
			return err
		}
		job := &uiJob{Key: "s", Path: "design.fig", Kind: "screen", Deferred: map[string]string{"old": "1:3"}}
		drawing := uiDrawing{Node: "1:3", Snapshot: "saved", MissingDestinations: []string{"active"}}
		if _, err := saveUIDrawing(ctx, tx, "r", job, drawing); err != errMachineReply {
			t.Fatal("an active link could be pruned", err)
		}
		drawing.MissingDestinations = []string{"old"}
		if _, err := saveUIDrawing(ctx, tx, "r", job, drawing); err != nil {
			return err
		}
		var remaining int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_flows WHERE instance_id='old'").Scan(&remaining); err != nil || remaining != 0 {
			t.Fatal("missing destination retained", err)
		}
		for _, stmt := range []string{
			"INSERT INTO ui_flows(repository_id,screen_key,instance_id,destination_key) VALUES ('r','s','1:2','s')",
			"INSERT INTO ui_evidence(repository_id,evidence_hash,verdict,scores,browser_crop,design_crop) VALUES ('r','hash','review','{}',$1,$2)",
			"INSERT INTO ui_regions(repository_id,item_key,element,x,y,width,height,evidence_hash) VALUES ('r','k','button',0,0,1,2,'hash')",
			"DELETE FROM repositories WHERE id='r'",
		} {
			var args []any
			if strings.Contains(stmt, "$1") {
				args = []any{[]byte("a"), []byte("b")}
			}
			if _, err := tx.Exec(ctx, stmt, args...); err != nil {
				return err
			}
		}
		for _, name := range []string{"ui_items", "ui_flows", "ui_regions", "ui_evidence"} {
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+name).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				t.Errorf("%s retained %d rows", name, count)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUIRetirement(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkUIRetirement(t, migrated.NewStore(t, "ui_retirement", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db := migrated.OpenSQLite(t, parts...)
		checkUIRetirement(t, db)
	})
}

// A retired master or click target takes the checks of its own screens only.
func checkUIRetirement(t *testing.T, db *store.Store) {
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
			return err
		}
		items := []*link.UiItem{{Key: "master", SourcePath: "web/kit.ts", Name: "Legacy", State: "Default"}}
		for _, key := range []string{"instance", "click", "target", "unrelated"} {
			items = append(items, &link.UiItem{Key: key, SourcePath: "web/routes.ts", Route: "/" + key, State: "Ready"})
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", items, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=true"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET capture=$1 WHERE item_key='instance'", []byte(`{"script":{"instances":[{"key":"master"}]}}`)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO ui_flows(repository_id,screen_key,instance_id,destination_key) VALUES ('r','click','1:2','target')"); err != nil {
			return err
		}
		checked := func() string {
			t.Helper()
			rows, err := tx.Query(ctx, "SELECT item_key FROM ui_items WHERE checked ORDER BY item_key")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var keys []string
			for rows.Next() {
				var key string
				if err := rows.Scan(&key); err != nil {
					t.Fatal(err)
				}
				keys = append(keys, key)
			}
			return strings.Join(keys, " ")
		}
		// A changed capture invalidates the dependent page even if the
		// editor preserved the master's drawing byte for byte.
		master := &uiJob{Key: "master", Kind: "component", Path: "d.fig", Capture: uiCapture{State: []byte(`["changed"]`)}}
		if _, err := saveUIDrawing(ctx, tx, "r", master, uiDrawing{Node: "1:2", Preserved: true}); err != nil {
			return err
		}
		if got := checked(); got != "click target unrelated" {
			t.Fatal("after the master was recaptured:", got)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=true"); err != nil {
			return err
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", nil, []*link.UiItem{{SourcePath: "web/kit.ts", Name: "Legacy"}}); err != nil {
			return err
		}
		if got := checked(); got != "click target unrelated" {
			t.Fatal("after the master left:", got)
		}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "commit", nil, []*link.UiItem{{SourcePath: "web/routes.ts", Route: "/target"}}); err != nil {
			return err
		}
		if got := checked(); got != "unrelated" {
			t.Fatal("after the click target left:", got)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%#v", err)
	}
}

func TestUIInventoryKeys(t *testing.T) {
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{
		{Part: web.ImportPart_IMPORT_PART_INTERFACE, Component: "web", Timing: web.ImportExtraChoice_TIMING_NOW},
		{Part: web.ImportPart_IMPORT_PART_INTERFACE, Component: "web/skip", Timing: web.ImportExtraChoice_TIMING_SKIP},
		{Part: web.ImportPart_IMPORT_PART_INTERFACE, Component: "web/later", Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
	}}
	c := &link.UiComponent{SourcePath: "web/button.ts", Name: "Button", States: []string{"Default", "Disabled"}}
	req := &link.RecordUiInventoryRequest{Cell: "web", Components: []*link.UiComponent{c}, Screens: []*link.UiScreen{{SourcePath: "web/router.ts", Route: "/home", States: []string{"Default"}}}}
	got := uiInventory(extras, req).items
	if len(got) != 3 || got[0].Key == got[1].Key || got[2].Route != "/home" {
		t.Fatal(got)
	}
	c.States = []string{"Disabled"}
	if again := uiInventory(extras, req).items; len(again) != 2 || again[0].Key != got[1].Key {
		t.Fatal("unstable keys", again)
	}
	for _, source := range []string{"web/skip/Button.ts", "web/later/Button.ts", "web/../button.ts", "web2/button.ts", "/web/button.ts"} {
		c.SourcePath = source
		if uiInventory(extras, req).items != nil {
			t.Fatal("accepted out of scope", source)
		}
	}
	c.SourcePath = "web/button.ts"
	c.States = []string{"Disabled", "Disabled"}
	if uiInventory(extras, req).items != nil {
		t.Fatal("accepted duplicate state")
	}
}

func TestUIScriptScope(t *testing.T) {
	component := &link.UiItem{SourcePath: "Button.ts"}
	screen := &link.UiItem{Route: "/home"}
	script := &link.UiPageScript{Route: "/home", Selector: "button", Defaults: []*link.UiText{{Property: "Label"}}}
	if !validUIScript(component, script) || validUIScript(screen, script) {
		t.Fatal("component selector")
	}
	script.Selector = ""
	script.Defaults = nil
	script.Instances = []*link.UiInstance{{Key: "k", Selector: ".one", Overrides: []*link.UiText{{Property: "Label", Value: ""}}}}
	if !validUIScript(screen, script) || validUIScript(component, script) {
		t.Fatal("screen selector")
	}
	for _, name := range []string{"of", "x", "name", "constructor", "prototype", "two words", "with-dash"} {
		script.Instances[0].Overrides[0].Property = name
		if !validUIScript(screen, script) {
			t.Fatalf("rejected text property %q", name)
		}
	}
	script.Instances[0].Overrides = append(script.Instances[0].Overrides, &link.UiText{Property: "with-dash"})
	if validUIScript(screen, script) {
		t.Fatal("accepted duplicate property")
	}
	for _, name := range []string{"", " ", "bad\nname", strings.Repeat("x", 49)} {
		script.Instances[0].Overrides = []*link.UiText{{Property: name}}
		if validUIScript(screen, script) {
			t.Fatalf("accepted invalid property %q", name)
		}
	}
	script.Instances = nil
	script.Route = "//outside"
	if validUIScript(screen, script) {
		t.Fatal("external route")
	}
}

func TestUISourceMatches(t *testing.T) {
	for _, tc := range []struct {
		file, route, name, data string
		want                    bool
	}{
		{"web/buttons.ts", "", "Button", "export function Button(){}", true},
		{"web/buttons.ts", "", "Button", "export function MyButton(){}", false},
		{"web/routes.ts", "/next", "", "routes=['/next']", true},
		{"web/routes.ts", "/no", "", "routes=['/none']", false},
		{"web/routes.ts", "/users/7?tab=a", "", "path: '/users/:id'", true},
		{"web/app/settings/page.tsx", "/settings", "", "export default Settings", true},
		{"web/routes.ts", "/account/settings", "", "children: [{path: 'settings'}]", true},
		{"web/routes.ts", "/account/profile", "", "children: [{path: 'settings'}]", false},
		{"web/routes.ts", "/account/settings", "", "title: 'settings'", false},
		{"web/routes.ts", "/account/settings", "", "path: '/settings'", false},
		{"web/routes.ts", "/p/123/x", "", "href = `/p/${id}/x`", true},
		{"web/routes.ts", "/p/123/y", "", "href = `/p/${id}/x`", false},
		{"web/app/(group)/x/page.tsx", "/x", "", "export default X", true},
		{"web/routes/settings._index.tsx", "/settings", "", "export default Settings", true},
		{"web/routes/teams.$id.settings.tsx", "/teams/7/settings", "", "export default Settings", true},
		{"web/pages/index.tsx", "/", "", "export default App", true},
	} {
		if uiSourceMatches(&link.UiItem{SourcePath: tc.file, Route: tc.route, Name: tc.name}, []byte(tc.data)) != tc.want {
			t.Error(tc)
		}
	}
}

func TestUIFileQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Service{}
		job := &uiJob{Path: "design.fig", owner: place{machine: "m", checkout: "lead"}}
		unlock, err := s.lockUI(t.Context(), job)
		if err != nil {
			t.Fatal(err)
		}
		other := *job
		other.Path = "other.fig"
		release, err := s.lockUI(t.Context(), &other)
		if err != nil {
			t.Fatal(err)
		}
		release()
		entered := make(chan struct{})
		go func() {
			release, err := s.lockUI(t.Context(), job)
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			close(entered)
		}()
		synctest.Wait()
		select {
		case <-entered:
			t.Fatal("two writers entered the same drawing")
		default:
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := s.lockUI(ctx, job); err != context.Canceled {
			t.Fatal(err)
		}
		unlock()
		<-entered
		synctest.Wait()
		if len(s.uiQueues) != 0 {
			t.Fatal("idle queue leaked")
		}
	})
}

func TestUICheckValidity(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			parts := []store.Migrations{agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()}
			var db *store.Store
			if backend == "SQLite" {
				db = migrated.OpenSQLite(t, parts...)
			} else {
				db = migrated.NewStore(t, "ui_valid", parts...)
			}
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
					return err
				}
				for _, key := range []string{"unchanged", "changed", "stale", "click", "target"} {
					digest := "before"
					if key == "stale" {
						digest = "other"
					}
					if _, err := tx.Exec(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,route,state,node_id,design_path,checked,checked_digest,valid_digest)
 VALUES ('r',$1,'web','web/router.ts','/','ready',$1,'d.fig',true,$2,$2)`, key, []byte(digest)); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, "INSERT INTO ui_flows VALUES ('r','click','link','target')"); err != nil {
					return err
				}
				if err := carryUIChecks(ctx, tx, "r", &uiJob{Path: "d.fig", Key: "target"}, []byte("before"), []byte("after"), []string{"unchanged", "stale", "click"}); err != nil {
					return err
				}
				var key string
				if err := tx.QueryRow(ctx, "SELECT item_key FROM ui_item_proofs WHERE checked AND current_digest=$1 AND checked_digest=$2", []byte("after"), []byte("before")).Scan(&key); err != nil || key != "unchanged" {
					t.Fatalf("lost check or final digest changed %q %v", key, err)
				}
				var n int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE checked").Scan(&n); err != nil || n != 1 {
					t.Fatalf("retained %d checks %v", n, err)
				}
				// An unfinished check must have proof at every step. A later
				// unchanged save cannot repair an earlier gap in that proof.
				if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=false,checked_digest=$1,valid_digest=$1", []byte("before")); err != nil {
					return err
				}
				// The saved screen was unrelated, but the editor could not
				// prove that the destination of "click" survived that save.
				if err := carryUIChecks(ctx, tx, "r", &uiJob{Path: "d.fig", Key: "stale"}, []byte("before"), []byte("middle"), []string{"unchanged", "click"}); err != nil {
					return err
				}
				if err := carryUIChecks(ctx, tx, "r", &uiJob{Path: "d.fig", Key: "stale"}, []byte("middle"), []byte("after"), []string{"unchanged", "changed", "click", "target"}); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE valid_digest IS NOT NULL OR checked").Scan(&n); err != nil || n != 1 {
					t.Fatalf("retained %d unfinished checks %v", n, err)
				}
				if err := tx.QueryRow(ctx, "SELECT item_key FROM ui_item_proofs WHERE NOT checked AND current_digest=$1 AND checked_digest=$2", []byte("after"), []byte("before")).Scan(&key); err != nil || key != "unchanged" {
					t.Fatalf("lost the rendered digest of a running check %q %v", key, err)
				}
				// A new capture can change a destination's recorded state while
				// the editor writes byte-for-byte identical content.
				if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=true,valid_digest=$1", []byte("same")); err != nil {
					return err
				}
				if err := carryUIChecks(ctx, tx, "r", &uiJob{Path: "d.fig", Key: "stale"}, []byte("same"), []byte("same"), []string{"click", "target"}, "target"); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE checked").Scan(&n); err != nil || n != 0 {
					t.Fatalf("retained %d checks without proof %v", n, err)
				}
				// A preserved drawing still gets a fresh browser capture.
				if err := clearUIChecks(ctx, tx, "r", []string{"click"}, []byte("same")); err != nil {
					return err
				}
				target := &uiJob{Path: "d.fig", Key: "target", Kind: "screen", Capture: uiCapture{State: []byte(`["changed"]`)}}
				if _, err := saveUIDrawing(ctx, tx, "r", target, uiDrawing{Node: "target", Preserved: true}); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE item_key='click' AND valid_digest IS NOT NULL").Scan(&n); err != nil || n != 0 {
					t.Errorf("retained an unfinished check after a destination recapture %v", err)
				}
				// Invalidate screens that use any master in this turn.
				for key, master := range map[string]string{"changed": "first", "stale": "last", "unchanged": "other"} {
					capture := []byte(`{"script":{"instances":[{"key":"` + master + `"}]}}`)
					if _, err := tx.Exec(ctx, "UPDATE ui_items SET checked=true,capture=$2 WHERE item_key=$1", key, capture); err != nil {
						return err
					}
				}
				if err := clearUIChecks(ctx, tx, "r", []string{"stale"}, []byte("same")); err != nil {
					return err
				}
				if err := invalidateDependents(ctx, tx, "r", "first", "last"); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE (checked OR valid_digest IS NOT NULL) AND item_key IN ('stale','changed')").Scan(&n); err != nil || n != 0 {
					t.Fatalf("retained %d dependent screens %v", n, err)
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM ui_items WHERE checked").Scan(&n); err != nil || n != 1 {
					t.Fatalf("lost independent screen %v", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInventoryRefreshKeepsEvidenceOnUnreleasedItems(t *testing.T) {
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); err != nil {
			return err
		}
		items := []*link.UiItem{{Key: "old", SourcePath: "web/kit.ts", Name: "Cart", State: "Open"}, {Key: "kept", SourcePath: "web/kit.ts", Name: "Login", State: "Open"}}
		if err := saveUIItems(ctx, tx, "r", "p", "web", "", "first", items, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET source_commit='' WHERE item_key='old'`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE ui_items SET capture=$1,checked=true WHERE item_key='kept'`, []byte("picture")); err != nil {
			return err
		}
		// Repeating an inventory after the comparison must preserve the
		// original state even as the team adds another state to the same symbol.
		items = append(items, &link.UiItem{Key: "new", SourcePath: "web/kit.ts", Name: "Login", State: "Hover"})
		for _, revision := range []string{"notes", "map"} {
			if _, err := tx.Exec(ctx, "UPDATE ui_items SET verified_through=$1 WHERE source_commit<>''", revision); err != nil {
				return err
			}
			if err := saveUIItems(ctx, tx, "r", "p", "web", "", revision, items, nil); err != nil {
				return err
			}
			for key, want := range map[string]string{"old": "notes", "kept": "first", "new": "notes"} {
				var source string
				var checked, captured bool
				if err := tx.QueryRow(ctx, "SELECT source_commit,checked,capture IS NOT NULL FROM ui_items WHERE item_key=$1", key).Scan(&source, &checked, &captured); err != nil {
					return err
				}
				if source != want || checked != (key == "kept") || captured != checked {
					t.Fatalf("at %s %s got source %q, checked %v, captured %v", revision, key, source, checked, captured)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
