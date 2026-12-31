package board

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestObserveCatalog(t *testing.T) {
	id := strings.Repeat("1", 40)
	digest := strings.Repeat("a", 64)
	raw := `{"Files":{"cart.html":"` + id + `","en.messages.mjs":"` + id + `"},"Catalogs":{"en.messages.mjs":{"Indices":[0,16383],"Digest":"` + digest + `"}}}`
	if !new(previewProof).observe([]byte(raw), "viewed") {
		t.Error("a valid catalog observation must contribute to the preview proof")
	}
	for name, bad := range map[string]string{
		"unknown field":   strings.Replace(raw, `"Files"`, `"extra":1,"Files"`, 1),
		"wrong case":      strings.Replace(raw, `"Indices"`, `"indices"`, 1),
		"duplicate field": strings.Replace(raw, `"Indices"`, `"Indices":[3],"Indices"`, 1),
		"duplicate file":  strings.Replace(raw, `"cart.html"`, `"cart.html":"`+id+`","cart.html"`, 1),
		"extra proof":     strings.Replace(raw, `"en.messages.mjs"`, `"other.messages.mjs"`, 1),
		"wrong module":    strings.ReplaceAll(raw, "en.messages.mjs", "en.mjs"),
		"invalid path":    strings.ReplaceAll(raw, "en.messages.mjs", "../en.messages.mjs"),
		"invalid id":      strings.Replace(raw, id, strings.Repeat("x", 40), 1),
		"invalid digest":  strings.Replace(raw, digest, strings.ToUpper(digest), 1),
		"short digest":    strings.Replace(raw, digest, id, 1),
		"trailing data":   raw + `{}`,
		"unknown read":    strings.Replace(raw, `"Digest"`, `"Extra":1,"Digest"`, 1),
	} {
		if new(previewProof).observe([]byte(bad), "viewed") {
			t.Error(name)
		}
	}
	tooMany := make([]int, 2049)
	for i := range tooMany {
		tooMany[i] = i
	}
	overLimit, _ := json.Marshal(tooMany)
	for _, indices := range []string{string(overLimit), "[]", "null", "[null]", "[-1]", "[1,1]", "[1,0]", "[16384]", "[0.5]"} {
		if new(previewProof).observe([]byte(strings.Replace(raw, "[0,16383]", indices, 1)), "viewed") {
			t.Error(indices)
		}
	}
}

func TestCatalogReads(t *testing.T) {
	const name = "en.messages.mjs"
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	digest := strings.Repeat("1", 64)
	files := map[string]string{"cart.html": a, name: b}
	all := func(string, CatalogRead) bool { return true }
	traced := func(i int) CatalogRead { return CatalogRead{[]int{i}, digest} }
	proof := func(reads ...CatalogRead) previewProof {
		t.Helper()
		p := previewProof{Entry: "cart.html", Files: map[string]string{"cart.html": a}}
		for _, r := range reads {
			if !p.observeFile(name, a, r) {
				t.Fatal("unexpected observation conflict")
			}
		}
		return p
	}
	p := proof(traced(1), traced(2), traced(1))
	if !p.matches(files, all) || len(p.Catalogs[name]) != 2 || p.matches(files, nil) {
		t.Fatal("expected two distinct proofs to be required")
	}
	for _, i := range []int{1, 2} {
		if p.matches(files, func(_ string, read CatalogRead) bool { return read.Indices[0] != i }) {
			t.Fatal("a saved read was ignored", i)
		}
	}
	for _, id := range []string{"", strings.Repeat("x", 40), strings.Repeat("c", 64)} {
		if p.matches(map[string]string{"cart.html": a, name: id}, all) {
			t.Fatal("missing or malformed current ID", id)
		}
	}
	for _, mixed := range []previewProof{
		proof(CatalogRead{}, traced(0)),
		proof(traced(0), CatalogRead{}, traced(2)),
		proof(traced(1), CatalogRead{}),
	} {
		if mixed.matches(files, all) || !mixed.matches(mixed.Files, nil) {
			t.Fatal("untraced reads require exact matching")
		}
	}
	for i := 3; i <= 64; i++ {
		p.observeFile(name, a, traced(i))
	}
	if !p.matches(files, all) {
		t.Fatal("lost proof at limit")
	}
	p.observeFile(name, a, traced(65))
	p.observeFile(name, a, traced(1))
	if p.matches(files, all) {
		t.Fatal("truncated proof reused")
	}
}

func TestCatalogReviewInstructions(t *testing.T) {
	labels := strings.Split(strings.Repeat("screen:home (desktop),", 435), ",")
	for _, msg := range []string{reuseInstructions(labels[:1], nil), reuseInstructions(labels, nil), reuseInstructions(labels, []string{"open screen:cart"})} {
		if !strings.Contains(msg, "catalog diff") || !strings.Contains(msg, "independent verdict") || strings.Contains(msg, "same saved files") {
			t.Fatal(msg)
		}
	}
}

func TestAcceptedCatalogReuse(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { testCatalogReuse(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testCatalogReuse(t, newFixture(t)) })
}

func testCatalogReuse(t *testing.T, f *fixture) {
	const goal = "- [screen:cart] Click Cart."
	const file = "en.messages.mjs"
	id := f.plan(lead, goal).SprintId
	f.write("catalog reads across registrations", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec("CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)")
		exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory','Screens: cart',false),($1,2,'collect','first',false),($1,3,'collect','second',false)", id)
		a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
		record := func(rev int, commit string) {
			t.Helper()
			raw, err := proto.Marshal(&link.RecordMocksRequest{Commit: commit, Screens: []*link.MockScreenRecord{{Id: "cart", Path: "cart.html"}}})
			if err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO mockup_revisions VALUES('project:p1',$1,$2)", rev, raw)
		}
		scope := make([]byte, 32)
		checks := acceptance.Checks("sprint/"+id, goal, "")
		get := func(sub int) browserResult {
			t.Helper()
			r, err := reviewObservations(ctx, tx, "p1", id, sub, scope, checks, true)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		observe := func(rev, index, style int, action, outcome string) {
			t.Helper()
			files := map[string]string{"cart.html": a, file: a}
			raw, _ := json.Marshal(files)
			if index >= 0 {
				raw, _ = json.Marshal(map[string]any{"Files": files, "Catalogs": map[string]CatalogRead{file: {[]int{index}, strings.Repeat("1", 64)}}})
			}
			exec("INSERT INTO import_preview_observations VALUES ($1,2,$2,$3,'screen:cart','','desktop','reviewer',$4,$4,$5,$6,$7)", id, scope, rev, []byte(action), outcome, raw, style)
		}
		record(1, a)
		record(2, a)
		observe(1, 0, 0, "before", "viewed")
		observe(2, 1, 1, "dark", "viewed")
		observe(2, 2, 0, string(SweepAction()), "changed")
		observe(2, 2, 0, "click-again", "changed")
		first := get(2)
		if first.gap != "" || len(first.pass.Items) != 1 || len(first.pass.Items[0].Catalogs[file]) != 3 {
			t.Fatal("missing click, theme or earlier reads", first)
		}
		observe(2, -1, 1, "untraced", "viewed")
		if got := get(2); len(got.pass.Items) != 1 || len(got.pass.Items[0].Catalogs) > 0 {
			t.Fatal("untraced theme lost", got)
		}
		exec("DELETE FROM import_preview_observations WHERE action_sha256=$1", []byte("untraced"))
		observe(2, 4, 0, "diagnostic", "diagnostic:viewed")
		if got := get(2); len(got.pass.Items) != 0 {
			t.Fatal("diagnostic contributed evidence", got)
		}
		exec("DELETE FROM import_preview_observations WHERE action_sha256=$1", []byte("diagnostic"))
		save := func(p previewPass) {
			t.Helper()
			if err := savePreviewPass(ctx, tx, id, p); err != nil {
				t.Fatal(err)
			}
		}
		save(first.pass)
		original := func() {
			t.Helper()
			_, got, err := AcceptedPreviewInputs(ctx, tx, "p1")
			if err != nil || len(got) != 1 || !slices.Equal(got[file], []string{a}) {
				t.Fatal("lost original catalog identity", got, err)
			}
		}
		original()
		record(3, b)
		register := func(rev int, files map[string]string, changed int) {
			t.Helper()
			match := func(name string, read CatalogRead) bool {
				return name == file && read.Digest == strings.Repeat("1", 64) && !slices.Contains(read.Indices, changed)
			}
			if err := SavePreviewFiles(ctx, tx, "p1", rev, files, match); err != nil {
				t.Fatal(err)
			}
		}
		files := map[string]string{"cart.html": a, file: b}
		for _, changed := range []int{0, 1, 2} {
			register(3, files, changed)
			if get(3).gap == "" {
				t.Fatal("a changed read was ignored", changed)
			}
		}
		encoded, _ := json.Marshal(first.pass)
		for _, malformed := range []string{
			strings.Replace(string(encoded), `"Indices":[0]`, `"Indices":[null]`, 1),
			strings.Replace(string(encoded), `"Indices":[0]`, `"Indices":[1],"Indices":[0]`, 1),
			strings.Replace(string(encoded), `"Indices":[0]`, `"Unknown":true,"Indices":[0]`, 1),
		} {
			exec("UPDATE import_preview_passes SET evidence=$1 WHERE sprint_id=$2", []byte(malformed), id)
			register(3, files, 3)
			if get(3).gap == "" {
				t.Error("malformed saved evidence was accepted")
			}
		}
		save(first.pass)
		register(3, files, 3)
		if get(3).gap != "" {
			t.Fatal("unused value prevented reuse")
		}
		exec("UPDATE import_preview_passes SET matched_indices=$1 WHERE sprint_id=$2", []byte("[null]"), id)
		if get(3).gap == "" {
			t.Error("malformed match selected the first proof")
		}
		register(3, files, 3)
		for _, partial := range []map[string]string{nil, {"cart.html": a}, {file: b}} {
			register(3, partial, 3)
			if get(3).gap == "" {
				t.Fatal("stale match after repeated partial verification", partial)
			}
			register(3, files, 3)
		}
		inherited := get(3)
		if inherited.gap != "" || len(inherited.reused) != 1 {
			t.Fatal("A to B should carry", inherited)
		}
		save(inherited.pass)
		original()
		record(4, c)
		files[file] = c
		register(4, files, 1)
		register(3, files, 3)
		if get(4).gap == "" {
			t.Fatal("B to C reused changed theme text")
		}
		register(4, files, 3)
		if get(4).gap != "" {
			t.Fatal("lost original reads")
		}
		if err := InvalidatePreviewPass(ctx, tx, id); err != nil {
			return err
		}
		register(4, files, 3)
		if get(4).gap == "" {
			t.Fatal("late lookup resurrected rejected review")
		}
		// A lazy catalog loaded only by the first click can disappear
		// entirely when a peer exhausts the history window.
		exec("DELETE FROM import_preview_observations")
		observe(1, 2, 0, "lazy", "changed")
		html, _ := json.Marshal(map[string]string{"cart.html": a})
		for rev := 5; rev <= 22; rev++ {
			record(rev, a)
			exec("INSERT INTO import_preview_observations VALUES ($1,2,$2,$3,'screen:cart','','desktop','reviewer',$4,$4,'changed',$5,0)", id, scope, rev, SweepAction(), html)
		}
		if got := get(2); got.gap != "" || len(got.pass.Items) != 0 {
			t.Fatal("truncated history produced a reusable proof", got)
		}
		return nil
	})
}

func TestPartialCatalogRecheck(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { testPartialCatalogRecheck(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testPartialCatalogRecheck(t, newFixture(t)) })
}

func testPartialCatalogRecheck(t *testing.T, f *fixture) {
	const goal = "- [screen:cart] Click Cart."
	const file = "en.messages.mjs"
	id := f.plan(lead, goal).SprintId
	f.write("rechecked screens keep matched reads", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec("CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea)")
		exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory','Screens: cart',false),($1,2,'collect','first',false),($1,3,'collect','second',false)", id)
		scope := make([]byte, 32)
		a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
		screen := &link.MockScreenRecord{Id: "cart", Path: "cart.html", States: []*link.MockStateRecord{{Name: "open", Path: "open.html"}}}
		record := func(rev int, commit string) {
			t.Helper()
			raw, err := proto.Marshal(&link.RecordMocksRequest{Commit: commit, Screens: []*link.MockScreenRecord{screen}})
			if err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO mockup_revisions VALUES('project:p1',$1,$2)", rev, raw)
		}
		observe := func(sub int, oid string, index, style int, action string) {
			t.Helper()
			for state, path := range map[string]string{"": "cart.html", "open": "open.html"} {
				files := map[string]string{path: a, file: oid}
				if style == 1 {
					files["dark.css"] = a
				}
				raw, _ := json.Marshal(files)
				if index >= 0 {
					raw, _ = json.Marshal(map[string]any{"Files": files, "Catalogs": map[string]CatalogRead{file: {[]int{index}, strings.Repeat("1", 64)}}})
				}
				outcome := "viewed"
				if state == "" && style == 0 {
					outcome = "changed"
				}
				exec("INSERT INTO import_preview_observations VALUES ($1,$2,$3,$2,'screen:cart',$4,'desktop','reviewer',$5,$5,$6,$7,$8)", id, sub, scope, state, []byte(action), outcome, raw, style)
			}
		}
		get := func(sub int) browserResult {
			t.Helper()
			r, err := reviewObservations(ctx, tx, "p1", id, sub, scope, acceptance.Checks("sprint/"+id, goal, ""), true)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		register := func(rev int, oid string, changed int) {
			t.Helper()
			files := map[string]string{"cart.html": a, "open.html": a, "dark.css": a, file: oid}
			match := func(name string, read CatalogRead) bool {
				return name == file && !slices.Contains(read.Indices, changed)
			}
			if err := SavePreviewFiles(ctx, tx, "p1", rev, files, match); err != nil {
				t.Fatal(err)
			}
		}
		record(2, a)
		observe(2, a, 0, 0, string(SweepAction()))
		observe(2, a, 1, 1, "dark")
		observe(2, a, 2, 0, "click")
		if err := savePreviewPass(ctx, tx, id, get(2).pass); err != nil {
			return err
		}
		record(3, b)
		register(3, b, 4)
		if got := get(3); len(got.reused) != 2 {
			t.Fatal("expected both prior checks to match", got)
		}
		observe(3, b, 0, 0, string(SweepAction()))
		observe(3, b, 3, 0, "new")
		second := get(3)
		if second.gap != "" || len(second.pass.Items) != 2 {
			t.Fatal("missing fresh checks", second)
		}
		for _, proof := range second.pass.Items {
			if proof.Files[file] != b || proof.Files["dark.css"] != a || len(proof.Catalogs[file]) != 4 {
				t.Error("partial recheck dropped a read", proof.State)
			}
		}
		observe(3, b, -1, 1, "untraced")
		for _, proof := range get(3).pass.Items {
			if proof.Files[file] != b || len(proof.Catalogs[file]) != 0 {
				t.Error("untraced recheck must pin the current ID", proof.State)
			}
		}
		exec("DELETE FROM import_preview_observations WHERE action_sha256=$1", []byte("untraced"))
		if err := savePreviewPass(ctx, tx, id, second.pass); err != nil {
			return err
		}
		record(4, c)
		for _, changed := range []int{1, 2, 3} {
			register(4, c, changed)
			if got := get(4); got.gap == "" || len(got.reused) != 0 {
				t.Error("a partial recheck erased an earlier dependency", changed, got.reused)
			}
		}
		register(4, c, 4)
		if got := get(4); len(got.reused) != 2 {
			t.Fatal("unused value blocked valid reuse", got)
		}
		return nil
	})
}

func TestCommonPreviewInputs(t *testing.T) {
	id := strings.Repeat("a", 40)
	plain := `{"cart.html":"` + id + `","en.messages.mjs":"` + id + `"}`
	traced := `{"Files":` + plain + `,"Catalogs":{"en.messages.mjs":{"Indices":[1],"Digest":"` + strings.Repeat("b", 64) + `"}}}`
	for _, other := range []string{plain, traced, strings.Replace(traced, "[1]", "[2]", 1)} {
		if got := CommonPreviewInputs([]byte(other), []byte(traced)); string(got) != plain {
			t.Error("repeated inputs must keep exact file IDs", string(got))
		}
	}
	for _, other := range []string{"", "{}", strings.Replace(plain, id, strings.Repeat("c", 40), 1), strings.Replace(plain, "cart.html", "other.html", 1), strings.Replace(traced, "[1]", "[null]", 1)} {
		if got := CommonPreviewInputs([]byte(other), []byte(traced)); got != nil {
			t.Error("invalid or conflicting inputs retained", string(got))
		}
	}
	if CommonPreviewInputs(nil, nil) != nil {
		t.Error("two missing reads are not evidence")
	}
}
