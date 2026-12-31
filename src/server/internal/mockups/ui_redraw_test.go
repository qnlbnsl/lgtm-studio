package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func redrawCapture(t *testing.T, title string, x int) uiCapture {
	pic := image.NewRGBA(image.Rect(0, 0, 300, 200))
	pic.Set(x, 40, color.White)
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	return uiCapture{
		Browser: b.Bytes(), State: json.RawMessage(`[["DIV"]]`), Fonts: json.RawMessage(`[]`), Landed: "/git",
		Layers: map[string]string{title: "2:5"}, Script: &pb.UiPageScript{Route: "/git"},
		Spec: json.RawMessage(fmt.Sprintf(`{"t":"frame","x":0,"y":0,"w":300,"h":200,"labels":[["#dialog",%q]],"controls":%q,"children":[{"t":"frame","x":40,"y":30,"layout":{"dir":"row","justify":"start","gap":%d},"children":[{"t":"text","x":0,"y":0,"text":%q,"name":%q,"click":"#title","w":%d,"h":20,"room":160,"align":"left","lines":1,"trunc":false},{"t":"instance","of":"close","x":220}]}]}`, title, strings.Repeat("a", 64), 220-len(title)*8, title, title, len(title)*8)),
	}
}

func TestUIRedraw(t *testing.T) {
	capture := func(s string, x int) uiCapture { return redrawCapture(t, s, x) }
	prior := capture("Merge branch", 64)
	next := capture("Merge now", 68)
	if d := screenRedraw(prior, next); d == nil || d.Layer != "2:5" || d.Text != "Merge now" || d.Room != 160 || !image.Pt(68, 40).In(d.area) {
		t.Fatal("the changed title was not isolated", d)
	}
	if d := screenRedraw(prior, prior); d == nil || d.Layer != "" {
		t.Fatal("identical evidence should require no drawing", d)
	}
	for _, change := range [][2]string{
		{`"gap":148`, `"gap":150`}, {`"lines":1`, `"lines":2`}, {`"trunc":false`, `"trunc":true`}, {`"room":160`, `"room":60`}, {`"x":220`, `"x":221`},
		{`"#dialog","Merge now"`, `"#dialog","Merge branch"`}, {`"#title"`, `"#changed"`}, {`"controls":"a`, `"controls":"b`},
		{`"of":"close"`, `"of":"open"`}, {`"labels"`, `"missing"`},
	} {
		bad := next
		bad.Spec = bytes.ReplaceAll(next.Spec, []byte(change[0]), []byte(change[1]))
		if bytes.Equal(next.Spec, bad.Spec) || screenRedraw(prior, bad) != nil {
			t.Errorf("redrew after %q", change)
		}
	}
	changed := capture("Merge now", 250)
	if screenRedraw(prior, changed) != nil {
		t.Fatal("unrelated pixels were ignored")
	}
	prior.Layers["Merge now"] = "other link"
	if screenRedraw(prior, next) != nil {
		t.Fatal("created an ambiguous click name")
	}
	delete(prior.Layers, "Merge now")
	next.State = json.RawMessage(`[["BUTTON"]]`)
	if screenRedraw(prior, next) != nil {
		t.Fatal("different controls were ignored")
	}
}

func TestUIRedrawStoredJSON(t *testing.T) {
	prior := redrawCapture(t, "Merge branch", 64)
	next := redrawCapture(t, "Merge now", 68)
	// The stored capture escapes JSON punctuation in the machine font
	// inventory and in control IDs, while the live runner does not.
	prior.Fonts = json.RawMessage(`[{"characters":"&<>"}]`)
	prior.State = json.RawMessage(`[["A","go>a&b"]]`)
	next.Fonts, next.State = prior.Fonts, prior.State
	stored, e := json.Marshal(prior)
	if e != nil {
		t.Fatal(e)
	}
	var reopened uiCapture
	if err := json.Unmarshal(stored, &reopened); err != nil {
		t.Fatal(err)
	}
	if screenRedraw(reopened, next) == nil {
		t.Fatal("escaped but identical controls and fonts blocked redraw")
	}
}

func TestUIRedrawProof(t *testing.T) {
	ctx := t.Context()
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	old := redrawCapture(t, "Merge branch", 64)
	next := redrawCapture(t, "Merge now", 68)
	version := strings.Repeat("a", 64)
	old.comparator, next.comparator = version, version
	var heights []int
	var mismatch bool
	s := New(Options{Store: db, Machines: designMachineFunc(func(_ string, r machinecalls.Request) machinecalls.Result {
		var data struct{ Browser, Design []byte }
		if !r.Call.GetHttpExchange().CompareUi || json.Unmarshal(r.Upload, &data) != nil {
			t.Fatal("unexpected machine operation")
		}
		cfg, e := png.DecodeConfig(bytes.NewReader(data.Browser))
		if e != nil {
			t.Fatal(e)
		}
		heights = append(heights, cfg.Height)
		regions := []byte("[]")
		if mismatch && cfg.Height < 200 {
			regions = []byte(`[{"Element":"wrong position"}]`)
		}
		return machinecalls.Result{Data: regions, Reply: &pb.CallReply{Result: &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200, Headers: []*pb.HttpHeader{{Name: "X-Studio-Comparator", Value: version}}}}}}
	})})
	j := uiJob{Key: "git", Kind: "screen", repo: "r", Node: "1:1", Snapshot: "snap", Capture: old}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, e := tx.Exec(ctx, "INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('r','Repo','main',true)"); e != nil {
			return e
		}
		return saveUIItems(ctx, tx, "r", "p", "web", "", "commit", []*pb.UiItem{{Key: "git", SourcePath: "web/routes.ts", Route: "/git", State: "Merge"}}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	run := func(pixels []byte) uiCheck {
		t.Helper()
		raw, _ := json.Marshal(uiCheck{Renders: [][]byte{pixels}, Placement: true, Interaction: true})
		check, e := s.compareUI(ctx, "r", &j, raw)
		if e != nil {
			t.Fatal(e)
		}
		return check
	}
	proof := run(old.Browser)
	digest := sha256.Sum256([]byte("working file"))
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		prior, _ := json.Marshal(old)
		comparisons, _, _ := proof.cacheData()
		_, e := tx.Exec(ctx, `UPDATE ui_items SET prior_capture=$1,comparisons=$2,prior_checked=true,prior_source_commit='earlier',prior_digest=$3,placement_ok=true,interaction_ok=true,visual_ok=true,snapshot='snap',node_id='1:1' WHERE item_key='git'`, prior, comparisons, digest[:])
		return e
	}); err != nil {
		t.Fatal(err)
	}
	j.Capture = next
	wrong := sha256.Sum256([]byte("manual edit"))
	if err := s.planRedraw(ctx, &j, wrong[:]); err != nil || j.Redraw != nil {
		t.Fatal("edited drawing was reused", j.Redraw, err)
	}
	if err := s.planRedraw(ctx, &j, digest[:]); err != nil || j.Redraw == nil {
		t.Fatal("no redraw", err)
	}
	run(next.Browser)
	if len(heights) != 2 || heights[0] != 200 || heights[1] >= 200 {
		t.Fatal("compared the whole screen for a local change", heights)
	}
	// A writer moved pixels on the far side of the screen.
	issue := image.NewRGBA(image.Rect(0, 0, 300, 200))
	issue.Set(68, 40, color.White)
	issue.Set(30, 175, color.White)
	var painted bytes.Buffer
	if err := png.Encode(&painted, issue); err != nil {
		t.Fatal(err)
	}
	run(painted.Bytes())
	if len(heights) != 3 || heights[2] != 200 {
		t.Fatal("trusted a different render", heights)
	}
	mismatch = true
	run(next.Browser)
	if len(heights) != 5 || heights[3] >= 200 || heights[4] != 200 {
		t.Fatal("a local disagreement did not receive the full check", heights)
	}
	j.Links = map[string]string{"2:5": "linked"}
	if err := s.planRedraw(ctx, &j, digest[:]); err != nil || j.Redraw != nil {
		t.Fatal("redrew a linked title", err)
	}
	j.Links = nil
	// A prior capture stays valid across another group's save only when
	// the reopened document proved its screen and masters unchanged.
	after := sha256.Sum256([]byte("another state"))
	j.Redraw = nil
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return carryUIChecks(ctx, tx, "r", &uiJob{Key: "other"}, digest[:], after[:], []string{"1:1"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.planRedraw(ctx, &j, after[:]); err != nil || j.Redraw == nil {
		t.Fatal("lost a proven unchanged baseline", err)
	}
}
