package mockups

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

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
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Timing: web.ImportExtraChoice_TIMING_NOW, Part: web.ImportPart_IMPORT_PART_INTERFACE}}}
	j := &uiJob{Key: "s", Path: "design.fig", Kind: "screen", Capture: uiCapture{Spec: []byte("{}")}}
	if _, err := saveUIDrawing(ctx, tx, "r", j, uiDrawing{Node: "1:3", Snapshot: "first"}); err != nil {
		return err
	}
	j.Snapshot = "first"
	if _, err := saveUIDrawing(ctx, tx, "r", j, uiDrawing{Node: "1:3", Snapshot: "edited", Preserved: true}); err != nil {
		return err
	}
	_, _, snap, _, err := uiItem(ctx, tx, "r", "p", "s", extras)
	if err != nil || snap != "first" {
		t.Fatal(err, snap)
	}
	// A component that loses a layer changes the screens that place it, but
	// a screen that a person edited keeps its guard.
	part := &uiJob{Key: "part", Path: "design.fig", Kind: "component", Capture: uiCapture{Spec: []byte("{}")}}
	for _, step := range [][3]string{{"edited", "wrong", "first"}, {"first", "second", "second"}, {"second", "first", "first"}} {
		if _, err = saveUIDrawing(ctx, tx, "r", part, uiDrawing{Node: "1:9", Snapshot: "part", Moved: map[string][]string{"1:3": {"other", step[0], step[1]}}}); err != nil {
			return err
		}
		if _, _, snap, _, err = uiItem(ctx, tx, "r", "p", "s", extras); err != nil || snap != step[2] {
			t.Fatal("screen changed by its component", err, snap)
		}
	}
	r := uiRegion{Element: "Save", W: 1, H: 1, Browser: testPNG(0), Design: testPNG(1), Scores: &pb.UiScores{Ssim: 1}}
	check := func() *pb.CheckUiItemResult {
		second := r
		second.X = r.X + 8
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
		reply, err := decideUI(ctx, tx, "r", "p", extras, &pb.DecideUiRegionRequest{EvidenceHash: hash, Verdict: choice, Reason: reason})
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
	// Three measures leave the region to a lead, and a lead may correct an explained defect.
	r.Scores = &pb.UiScores{Ssim: 1, Pixelmatch: 1, Local: 1}
	if check().Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_REVIEW {
		t.Fatal("three flags need review")
	}
	decide(pb.UiVerdict_UI_VERDICT_DEFECT, "The text is one pixel lower.", true)
	if check().VisualOk {
		t.Fatal("a defect passed")
	}
	decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, " ", false)
	decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "One pixel lower is a known limit.", true)
	if !check().VisualOk {
		t.Fatal("the corrected verdict is lost")
	}
	decide(pb.UiVerdict_UI_VERDICT_DEFECT, "Again.", false)
	r.Scores = &pb.UiScores{Ssim: 1, Tolerant: 1, Pixelmatch: 1, Local: 1}
	for i := 0; i <= 3; i++ {
		r.X = i
		r.Design = testPNG(uint8(i + 2))
		if v := check(); v.VisualOk || v.Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_DEFECT || int(v.Entries[0].Rounds) != i {
			t.Fatal(i, v)
		}
		decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "Clock", false)
		decide(pb.UiVerdict_UI_VERDICT_OVERRIDE, "Clock", false)
		decide(pb.UiVerdict_UI_VERDICT_DEFECT, "The clock differs.", true)
		decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "All four measures found it.", false)
		if int(check().Entries[0].Rounds) != i {
			t.Fatal("rerun counted as a fix")
		}
		decide(pb.UiVerdict_UI_VERDICT_OVERRIDE, "The clock changes.", i == 3)
	}
	if !check().VisualOk {
		t.Fatal("override lost")
	}
	// A picture that supplies the element is equal to itself. It passes only after a decision, which holds.
	r = uiRegion{Element: "A picture supplies 100% of this: date", W: 1, H: 1, Browser: testPNG(9), Design: testPNG(9), Scores: &pb.UiScores{}, Picture: true}
	if v := check(); v.VisualOk || v.Entries[0].Verdict != pb.UiVerdict_UI_VERDICT_REVIEW {
		t.Fatal("a picture passed by itself", v)
	}
	decide(pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, "The browser draws this control.", true)
	if !check().VisualOk {
		t.Fatal("the decision about a picture is lost")
	}
	unmeasured := r
	unmeasured.Picture = false
	if _, _, _, err := unmeasured.evidence(); err == nil {
		t.Fatal("a region without a difference was accepted")
	}
	found := uiCheck{Interaction: true, links: []uiLinkCheck{{Hash: "passed", AddressOnly: "Orders #2"}}, Problem: `The layer "card" has no fill.`, Pictures: `These layers are pictures: "date" (100%).`}
	if err := saveUICheck(ctx, tx, "r", "s", found); err != nil {
		return err
	}
	page, err := uiPage(ctx, tx, "r", "s", 0)
	if err != nil {
		return err
	}
	if p := page.GetCheckUiItem().GetProblems(); len(p) != 2 || !strings.HasSuffix(p[0], found.Problem) || p[1] != found.Pictures {
		t.Fatal("the agent does not learn what the check found", p)
	}
	if names := page.GetCheckUiItem().AddressOnly; len(names) != 1 || names[0] != "Orders #2" {
		t.Fatal("missing address-only source", names)
	}
	// An unreachable frame does not excuse another defect or a bad placement.
	found.blocked = frameLimitation([]int{2})
	found.Regions = []uiRegion{{Element: "Toolbar", W: 1, H: 1, Browser: testPNG(2), Design: testPNG(5), Scores: &pb.UiScores{Local: 1}}}
	if err := saveUICheck(ctx, tx, "r", "s", found); err != nil {
		return err
	}
	page, err = uiPage(ctx, tx, "r", "s", 0)
	got := page.GetCheckUiItem()
	if err != nil || got.GetVisualOk() || got.GetPlacementOk() || len(got.GetEntries()) != 1 ||
		len(got.GetProblems()) != 3 || !strings.Contains(got.Problems[0], "/ · Home") || !strings.Contains(got.Problems[0], "frame 2") {
		t.Fatal("the check must name the state, frame and unrelated problems", got, err)
	}
	// Link reports and image evidence share one cursor. The failure must
	// reach the list even when the other links span several pages.
	noisy := uiCheck{Placement: true, Regions: found.Regions}
	for range 100 {
		noisy.links = append(noisy.links, uiLinkCheck{Hash: "ok", AddressOnly: strings.Repeat("x", 600)})
	}
	noisy.links = append(noisy.links, uiLinkCheck{Problem: "Missing target"})
	if err := saveUICheck(ctx, tx, "r", "s", noisy); err != nil {
		return err
	}
	names, crops := 0, 0
	for offset := uint32(0); ; {
		page, err := uiPage(ctx, tx, "r", "s", offset)
		if err != nil {
			return err
		}
		detail := page.GetCheckUiItem()
		if offset == 0 && !strings.HasPrefix(uiResult("s", page).Reason, "Missing target") {
			t.Fatal("missing link failure")
		}
		names += len(detail.AddressOnly)
		crops += len(detail.Entries)
		if detail.NextOffset == nil {
			break
		}
		if *detail.NextOffset <= offset {
			t.Fatal("cursor did not advance")
		}
		offset = *detail.NextOffset
	}
	if names != 100 || crops != 1 {
		t.Fatal(names, crops)
	}
	if err := saveUICheck(ctx, tx, "r", "s", uiCheck{Placement: true, Interaction: true}); err != nil {
		return err
	}
	page, err = uiPage(ctx, tx, "r", "s", 0)
	if err != nil || len(page.GetCheckUiItem().GetProblems()) != 0 {
		t.Fatal("a clean check kept an old limitation", page, err)
	}
	return nil
}

func checkUINoisyPages(t *testing.T, ctx context.Context, tx *store.Tx) error {
	t.Helper()
	// Use incompressible full size crops. Two copies cannot fit on one page.
	noisy := func(seed uint64) []byte {
		src := image.NewNRGBA(image.Rect(0, 0, 192, 192))
		rng := rand.New(rand.NewPCG(seed, 77))
		for i := range src.Pix {
			src.Pix[i] = byte(rng.Uint32())
		}
		var data bytes.Buffer
		if err := png.Encode(&data, src); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	var regions []uiRegion
	for i := 0; i < 4; i++ {
		regions = append(regions, uiRegion{X: 192 * i, Element: "Noise", W: 192, H: 192, Scores: &pb.UiScores{Local: 1}, Browser: noisy(1), Design: noisy(uint64(i + 2))})
	}
	if err := saveUICheck(ctx, tx, "r", "s", uiCheck{Placement: true, Interaction: true, Regions: regions}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE ui_items SET cell='lib',source_path='lib/button.ts' WHERE item_key='k'"); err != nil {
		return err
	}
	if err := saveUICheck(ctx, tx, "r", "k", uiCheck{Placement: true, Interaction: true, Regions: regions[:1]}); err != nil {
		return err
	}
	seen := map[string]bool{}
	for offset := uint32(0); ; {
		reply, err := uiPage(ctx, tx, "r", "s", offset)
		if err != nil {
			return err
		}
		page := reply.GetCheckUiItem()
		if proto.Size(reply) > 64<<10 || len(page.Entries) != 1 {
			t.Fatal("invalid page size", proto.Size(reply))
		}
		row := page.Entries[0]
		if seen[row.EvidenceHash] || !uiPNG(row.BrowserPng) || !uiPNG(row.DesignPng) {
			t.Fatal("invalid evidence")
		}
		seen[row.EvidenceHash] = true
		if page.NextOffset == nil {
			break
		}
		if *page.NextOffset <= offset {
			t.Fatal("offset did not advance")
		}
		offset = *page.NextOffset
	}
	if len(seen) != len(regions) {
		t.Fatal("lost rows", len(seen))
	}
	extras := &web.ImportExtras{}
	for _, cell := range []string{"web", "lib"} {
		extras.Cells = append(extras.Cells, &web.ImportExtraChoice{Component: cell, Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_NOW})
	}
	hash, _, _, _ := regions[0].evidence()
	reply, err := decideUI(ctx, tx, "r", "p", extras, &pb.DecideUiRegionRequest{EvidenceHash: hash, Verdict: pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE, Reason: "Harmless sample data"})
	if err != nil || reply.GetDecideUiRegion().GetLocations() != 2 {
		t.Fatal("shared review", reply, err)
	}
	return nil
}

func TestUICropStaysReadable(t *testing.T) {
	// A wide crop with a one pixel line, on a ground that a PNG cannot pack.
	const w, h = 1232, 88
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewPCG(5, 77))
	for i := range src.Pix {
		src.Pix[i] = 240 + byte(rng.Uint32()&15)
		if i%4 == 3 || i/src.Stride == 40 {
			src.Pix[i] = 255 * byte(i%4/3)
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		t.Fatal(err)
	}
	small, err := uiCrop(data.Bytes(), w, h)
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(small))
	if err != nil {
		t.Fatal(err)
	}
	size := got.Bounds()
	if len(small) > uiCropBytes || size.Dx() < 200 || math.Abs(float64(size.Dx())/float64(size.Dy())-float64(w)/h) > 1 {
		t.Fatal("the crop is unreadable", len(small), size)
	}
	dark := 0
	for y := range size.Dy() {
		if r, _, _, _ := got.At(size.Dx()/2, y).RGBA(); r>>8 < 225 {
			dark++
		}
	}
	if dark == 0 {
		t.Fatal("the line is lost")
	}
}
