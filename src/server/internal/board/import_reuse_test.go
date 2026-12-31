package board

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestAcceptedPreviewReuse(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { testPreviewReuse(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testPreviewReuse(t, newFixture(t)) })
}

func testPreviewReuse(t *testing.T, f *fixture) {
	const goal = "- [screen:cart] Open Cart."
	id := f.plan(lead, goal).SprintId
	f.write("only one state changes", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec("CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)")
		exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory','Screens: cart',false),($1,2,'collect','first',false),($1,3,'collect','second',false)", id)
		record := &link.RecordMocksRequest{Commit: strings.Repeat("a", 40), Screens: []*link.MockScreenRecord{{Id: "cart", Path: "cart.html", States: []*link.MockStateRecord{{Name: "open", Path: "open.html"}}}}}
		add := func(rev int) {
			raw, err := proto.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO mockup_revisions VALUES('project:p1',$1,$2)", rev, raw)
		}
		add(1)
		checks := acceptance.Checks("sprint/"+id, goal, "")
		data := func(m map[string]string) []byte { b, _ := json.Marshal(m); return b }
		a, b := strings.Repeat("1", 40), strings.Repeat("2", 40)
		scope := make([]byte, 32)
		observe := func(sub, rev int, state, outcome string, inputs map[string]string) {
			exec("INSERT INTO import_preview_observations VALUES ($1,$2,$3,$4,'screen:cart',$5,'desktop','reviewer',$8,$8,$6,$7,0)", id, sub, scope, rev, state, outcome, data(inputs), SweepAction())
		}
		observe(2, 1, "", "changed", map[string]string{"cart.html": a, "computed.js": a, "shared.js": a})
		observe(2, 1, "open", "viewed", map[string]string{"open.html": a, "shared.js": a})
		get := func(sub int) browserResult {
			t.Helper()
			r, err := reviewObservations(ctx, tx, "p1", id, sub, scope, checks, true)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		exec("INSERT INTO import_preview_observations VALUES ($1,2,$2,1,'screen:cart','','desktop','reviewer',$3,$3,'viewed',$4,1)", id, scope, []byte("dark"), data(map[string]string{"cart.html": a, "dark.css": a}))
		record.Screens = append(record.Screens, &link.MockScreenRecord{Id: "peer", Path: "peer.html"})
		add(2)
		if r := get(2); r.gap != "" || len(r.pass.Items) != 2 || r.pass.Items[0].Revision != 1 {
			t.Fatalf("peer addition lost observed proof: %+v", r)
		}
		// A deliberately followed link is proof of navigation on a link-only
		// screen. It cannot stand in for Save on an interactive screen.
		nav := acceptance.Checks("sprint/"+id, "- [screen:cart] Click the link.", "")
		observe(1, 2, "", "viewed", nil)
		observe(1, 2, "open", "viewed", nil)
		exec("INSERT INTO import_preview_observations VALUES ($1,1,$2,2,'screen:cart','','desktop','reviewer',$3,$3,'navigated',NULL,0)", id, scope, []byte("link"))
		if gap, _, err := browserGap(ctx, tx, "p1", id, 1, scope, nav); err != nil || gap != "" {
			t.Fatal("a link-only screen required a button", gap, err)
		}
		exec("UPDATE import_preview_observations SET outcome='interactive' WHERE submission=1 AND state_name='' AND outcome='viewed'")
		if gap, _, err := browserGap(ctx, tx, "p1", id, 1, scope, nav); err != nil || gap == "" {
			t.Fatal("a link satisfied a source button", gap, err)
		}
		exec("DELETE FROM import_preview_observations WHERE submission=1")
		observe(2, 2, "", "failed", nil)
		if r := get(2); r.gap == "" || r.targets[0].Completed || !r.targets[1].Completed {
			t.Fatal("a prior check hid a failed sweep on the new registration")
		}
		exec("DELETE FROM import_preview_observations WHERE revision=2")
		exec("INSERT INTO import_preview_observations VALUES ($1,2,$2,1,'screen:cart','','desktop','reviewer',$3,$3,'runtime-failure',NULL,0)", id, scope, []byte("late"))
		if r := get(2); !r.repair || r.gap == "" {
			t.Fatal("a peer addition hid the late runtime failure", r.gap)
		}
		for i := 2; i <= 17; i++ {
			observe(2, i, "", "viewed", map[string]string{"cart.html": a})
			add(i + 1)
		}
		if r := get(2); !r.repair {
			t.Fatal("a failure aged out after 16 unrelated additions")
		}
		exec("DELETE FROM import_preview_observations WHERE outcome='runtime-failure' OR revision>1")
		exec("DELETE FROM mockup_revisions WHERE revision>=2")
		record.Screens = record.Screens[:1]
		first := get(2)
		if first.gap != "" {
			t.Fatal(first.gap)
		}
		if err := savePreviewPass(ctx, tx, id, first.pass); err != nil {
			return err
		}
		names, _, err := AcceptedPreviewInputs(ctx, tx, "p1")
		if err != nil || strings.Join(names, ",") != "cart.html,computed.js,dark.css,open.html,shared.js" {
			t.Fatal(names, err)
		}
		if get(3).gap == "" {
			t.Fatal("a new submission on the same revision inherited checks")
		}
		record.Commit = strings.Repeat("b", 40)
		add(2)
		if get(3).gap == "" {
			t.Fatal("missing proof was reused")
		}
		files := map[string]string{"cart.html": a, "computed.js": a, "dark.css": a, "open.html": b, "shared.js": a}
		save := func() {
			if err := SavePreviewFiles(ctx, tx, "p1", 2, files, nil); err != nil {
				t.Fatal(err)
			}
		}
		save()
		if r := get(3); !strings.Contains(r.gap, "1 remaining") || !strings.Contains(r.gap, "open") {
			t.Fatalf("expected one state missing: %+v", r)
		}
		files["computed.js"] = b
		save()
		if r := get(3); !strings.Contains(r.gap, "2 remaining") {
			t.Fatal("a script changed", r.gap)
		}
		files["computed.js"] = a
		files["open.html"] = a
		save()
		if r := get(3); r.gap != "" || len(r.reused) != 2 {
			t.Fatal("two identical states", r)
		}
		files["shared.js"] = b
		save()
		if r := get(3); len(r.reused) != 0 || !strings.Contains(r.gap, "2 remaining") {
			t.Fatal("both states loaded the changed script", r.gap)
		}
		files["shared.js"] = a
		files["dark.css"] = b
		save()
		if r := get(3); !strings.Contains(r.gap, "1 remaining") {
			t.Fatal("lost a theme dependency", r.gap)
		}
		files["dark.css"] = a
		save()
		orig := checks
		checks = acceptance.Checks("sprint/"+id, goal+" Different requirement.", "")
		if get(3).gap == "" {
			t.Fatal("changed requirement survived")
		}
		checks = orig
		inherited := get(3).pass
		if err := savePreviewPass(ctx, tx, id, inherited); err != nil {
			return err
		}
		record.Screens = append(record.Screens, &link.MockScreenRecord{Id: "other", Path: "other.html"})
		add(3)
		if err := SavePreviewFiles(ctx, tx, "p1", 3, files, nil); err != nil {
			return err
		}
		if r := get(3); r.gap != "" || len(r.reused) != 2 {
			t.Fatal("unrelated registration lost accepted observations", r.gap)
		}
		scope[0] = 1
		if get(3).gap == "" {
			t.Fatal("changed scope inherited on same submission")
		}
		scope[0] = 0
		observe(3, 3, "open", "failed", nil)
		if r := get(3); !strings.Contains(r.gap, "without clicks") {
			t.Fatal("old success hid current failure", r.gap)
		}
		return nil
	})
}

func TestLargePreviewSelection(t *testing.T) {
	labels := strings.Split(strings.Repeat("screen:home (desktop),", 435), ",")
	if msg := reuseInstructions(labels, []string{"open screen:cart"}); !strings.Contains(msg, "screen:cart") || len(msg) > 3072 {
		t.Fatal(msg)
	}
	if msg := reuseInstructions(labels, nil); !strings.Contains(msg, "All required browser") {
		t.Fatal(msg)
	}
}
