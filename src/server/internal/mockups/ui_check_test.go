package mockups

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func testPNG(n uint8) []byte {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	src.Set(0, 0, color.NRGBA{R: n, A: 255})
	var b bytes.Buffer
	_ = png.Encode(&b, src)
	return b.Bytes()
}
func checkUIRules(t *testing.T, ctx context.Context, tx *store.Tx) error {
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Selected: true, Part: web.ImportPart_IMPORT_PART_INTERFACE}}}
	j := &uiJob{Key: "s", Path: "design.fig", Kind: "screen", Capture: uiCapture{Spec: []byte("{}")}}
	if _, err := saveUIDrawing(ctx, tx, "r", j, uiDrawing{Node: "1:3", Snapshot: "first"}); err != nil {
		return err
	}
	j.Snapshot = "first"
	if _, err := saveUIDrawing(ctx, tx, "r", j, uiDrawing{Node: "1:3", Snapshot: "edited", Preserved: true}); err != nil {
		return err
	}
	_, _, snap, _, err := uiItem(ctx, tx, "r", "s", extras)
	if err != nil || snap != "first" {
		t.Fatal(err, snap)
	}
	r := uiRegion{Element: "Save", W: 1, H: 1, Browser: testPNG(0), Design: testPNG(1), Scores: &pb.UiScores{Ssim: 1}}
	check := func() *pb.CheckUiItemResult {
		second := r
		second.X = 8
		if err := saveUICheck(ctx, tx, "r", "s", uiCheck{Regions: []uiRegion{r, second}}); err != nil {
			t.Fatal(err)
		}
		page, err := uiPage(ctx, tx, "r", "s", 0)
		if err != nil || len(page.GetCheckUiItem().GetEntries()) != 1 {
			t.Fatal(page, err)
		}
		return page.GetCheckUiItem()
	}
	decide := func(choice pb.UiVerdict, reason string, allowed bool) {
		hash, _, _, _ := r.evidence()
		reply, err := decideUI(ctx, tx, "r", extras, &pb.DecideUiRegionRequest{EvidenceHash: hash, Verdict: choice, Reason: reason})
		if err != nil || (reply.GetDecideUiRegion().GetLocations() == 2) != allowed {
			t.Fatal(choice, err, reply)
		}
	}
	if check().Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_REVIEW {
		t.Fatal("a single flag needs review")
	}
	decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, " ", false)
	decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "Antialiasing", true)
	if v := check(); !v.VisualOk || v.InteractionOk || v.PlacementOk || len(v.Problems) != 2 {
		t.Fatal("independent checks", v)
	}
	r.Scores = &pb.UiScores{Ssim: 1, Tolerant: 1, Pixelmatch: 1, Local: 1}
	for i := 0; i <= 3; i++ {
		r.Design = testPNG(uint8(i + 2))
		if v := check(); v.VisualOk || v.Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_DEFECT || int(v.Entries[0].Rounds) != i {
			t.Fatal(i, v)
		}
		decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "Clock", false)
		decide(pb.UiVerdict_UI_VERDICT_OVERRIDE, "Clock", false)
		decide(pb.UiVerdict_UI_VERDICT_DEFECT, "The clock differs.", true)
		if int(check().Entries[0].Rounds) != i {
			t.Fatal("rerun counted as a fix")
		}
		decide(pb.UiVerdict_UI_VERDICT_OVERRIDE, "The clock changes.", i == 3)
	}
	if !check().VisualOk {
		t.Fatal("override lost")
	}
	return nil
}
