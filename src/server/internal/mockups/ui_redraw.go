package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"math"
	"reflect"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// A non-nil redraw with no layer means the screen is identical. The crop
// belongs to the server. The editor only needs the layer and its new text.
type uiRedraw struct {
	Layer, Before, Text, Name string
	Width, Room               float64
	area                      image.Rectangle
	baseline                  [32]byte
}

// Persisting a capture escapes punctuation in selectors, control IDs
// and machine font inventories. Normalize the live field the same way.
func sameCaptureField(stored, live json.RawMessage) bool {
	if len(stored) == 0 || len(live) == 0 {
		return false
	}
	if bytes.Equal(stored, live) {
		return true
	}
	encoded, err := json.Marshal(live)
	return err == nil && bytes.Equal(stored, encoded)
}

func screenRedraw(prior, live uiCapture) *uiRedraw {
	if prior.Preserved || prior.Script == nil || !proto.Equal(prior.Script, live.Script) ||
		prior.Landed != live.Landed || !sameCaptureField(prior.State, live.State) ||
		!sameCaptureField(prior.Fonts, live.Fonts) || len(prior.BlockedFrames)+len(live.BlockedFrames) > 0 {
		return nil
	}
	var a, b map[string]any
	if json.Unmarshal(prior.Spec, &a) != nil || json.Unmarshal(live.Spec, &b) != nil || a["t"] != "frame" || b["t"] != "frame" {
		return nil
	}
	controls, _ := a["controls"].(string)
	labels, ok := a["labels"].([]any)
	next, has := b["labels"].([]any)
	if len(controls) != 64 || !ok || !has || len(labels) != len(next) {
		return nil
	}
	if bytes.Equal(prior.Browser, live.Browser) && reflect.DeepEqual(a, b) {
		return &uiRedraw{}
	}

	// Permit one plain text layer. Compare the entire remaining tree,
	// including instance overrides, placements, locators and font metrics.
	var edit *uiRedraw
	var visit func(map[string]any, map[string]any, float64, float64) bool
	visit = func(old, now map[string]any, x, y float64) bool {
		dx, xok := now["x"].(float64)
		dy, yok := now["y"].(float64)
		if !xok || !yok {
			return false
		}
		x += dx
		y += dy
		if old["t"] == "text" && now["t"] == "text" && !reflect.DeepEqual(old["text"], now["text"]) {
			before, _ := old["text"].(string)
			text, _ := now["text"].(string)
			name, _ := now["name"].(string)
			previous, _ := old["name"].(string)
			if name != previous && (prior.Layers[name] != "" || len(prior.Repeated[name]) != 0) {
				return false
			}
			layer := prior.Layers[previous]
			w, _ := now["w"].(float64)
			oldWidth, _ := old["w"].(float64)
			h, _ := now["h"].(float64)
			room, _ := now["room"].(float64)
			if edit != nil || layer == "" || name == "" || before == "" || text == "" || len(text) > 4096 || strings.ContainsAny(text, "\n\r\t") ||
				now["lines"] != float64(1) || now["trunc"] != false || now["align"] != "left" || now["scale"] != nil ||
				now["prop"] != nil || now["value"] != nil || min(w, oldWidth, h) <= 0 || room < max(w, oldWidth) ||
				x < 0 || y < 0 || x+room > 4096 || y+h > 16384 {
				return false
			}
			edit = &uiRedraw{Layer: layer, Before: before, Text: text, Name: name, Width: w, Room: room,
				area: image.Rect(int(x), int(y), int(math.Ceil(x+max(w, oldWidth))), int(math.Ceil(y+h)))}
			old["name"], old["text"], old["w"] = name, text, w
		}
		children, _ := old["children"].([]any)
		others, _ := now["children"].([]any)
		if len(children) != len(others) {
			return false
		}
		// fitLayout infers the free space between two boxes from the
		// measured glyph width. The next control must not have moved.
		if len(children) == 2 {
			oldRow, ok := titleRow(old, children)
			newRow, still := titleRow(now, others)
			if ok && still {
				oldRow["gap"] = newRow["gap"]
			}
		}
		for i, child := range children {
			left, _ := child.(map[string]any)
			right, _ := others[i].(map[string]any)
			if !reflect.DeepEqual(left, right) && !visit(left, right, x, y) {
				return false
			}
		}
		return true
	}
	if !visit(a, b, 0, 0) || edit == nil {
		return nil
	}
	for i, v := range labels {
		old, _ := v.([]any)
		current, _ := next[i].([]any)
		if len(old) != 2 || len(current) != 2 {
			return nil
		}
		if old[1] == edit.Before {
			if current[1] != edit.Text {
				return nil
			}
			old[1] = edit.Text
		}
	}
	if !reflect.DeepEqual(a, b) || !outsideText(prior.Browser, live.Browser, edit.area) {
		return nil
	}
	return edit
}

func titleRow(frame map[string]any, children []any) (map[string]any, bool) {
	layout, _ := frame["layout"].(map[string]any)
	title, _ := children[0].(map[string]any)
	sibling, _ := children[1].(map[string]any)
	gap, gok := layout["gap"].(float64)
	left, lok := title["x"].(float64)
	width, wok := title["w"].(float64)
	right, rok := sibling["x"].(float64)
	return layout, layout["dir"] == "row" && layout["justify"] == "start" && title["t"] == "text" &&
		gok && lok && wok && rok && gap >= 0 && math.Abs(left+width+gap-right) < 0.01
}

// A canvas, a video frame or a CSS paint can change outside the measured
// tree. Compare every pixel outside the line before narrowing the check.
func outsideText(before, after []byte, area image.Rectangle) bool {
	if !uiPNG(before) || !uiPNG(after) {
		return false
	}
	a, b := screenPixels(before), screenPixels(after)
	if a == nil || b == nil || a.Rect != b.Rect || !area.In(a.Rect) || bytes.Equal(a.Pix, b.Pix) {
		return false
	}
	draw.Draw(a, area, b, area.Min, draw.Src)
	return bytes.Equal(a.Pix, b.Pix)
}

func screenPixels(data []byte) *image.RGBA {
	src, e := png.Decode(bytes.NewReader(data))
	if e != nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, src.Bounds(), src, image.Point{}, draw.Src)
	return dst
}

// The comparator looks at small groups of neighbouring pixels. Remember
// the rendered rows in aligned strips so a later redraw can prove that
// everything outside the changed strip and its neighbours stayed put.
const stripHeight = 64

func (p *uiComparison) renderedStrips(design []byte) *image.RGBA {
	pixels := screenPixels(design)
	if pixels == nil {
		return nil
	}
	for i := 0; i < len(pixels.Pix); i += stripHeight * pixels.Stride {
		digest := sha256.Sum256(pixels.Pix[i:min(i+stripHeight*pixels.Stride, len(pixels.Pix))])
		p.Strips = append(p.Strips, digest[:]...)
	}
	return pixels
}

// A changed design outside the text, any prior discrepancy, or a failed
// local comparison requires the full check with ordinary region evidence.
func (d *uiRedraw) crop(before, now uiComparison, browser []byte, pixels *image.RGBA) ([]byte, []byte) {
	if d == nil || d.Layer == "" || pixels == nil || len(now.Strips) != len(before.Strips) ||
		d.baseline != before.Input || before.Regions == nil || len(before.Regions) != 0 || !uiPNG(browser) {
		return nil, nil
	}
	width, height := pixels.Rect.Dx(), pixels.Rect.Dy()
	box := image.Rect(0, max(0, (d.area.Min.Y/stripHeight-1)*stripHeight), width, min(height, ((d.area.Max.Y-1)/stripHeight+2)*stripHeight))
	if !d.area.In(box) || box == pixels.Rect {
		return nil, nil
	}
	start, end := box.Min.Y/stripHeight*sha256.Size, (box.Max.Y+stripHeight-1)/stripHeight*sha256.Size
	if !bytes.Equal(before.Strips[:start], now.Strips[:start]) || !bytes.Equal(before.Strips[end:], now.Strips[end:]) {
		return nil, nil
	}
	page := screenPixels(browser)
	if page == nil || page.Rect != pixels.Rect {
		return nil, nil
	}
	var a, b bytes.Buffer
	if png.Encode(&a, page.SubImage(box)) != nil || png.Encode(&b, pixels.SubImage(box)) != nil {
		return nil, nil
	}
	return a.Bytes(), b.Bytes()
}

// Use only a passing check bound to the exact document and comparator.
// An earlier replacement preview may have provided different pixels.
func (s *Service) planRedraw(ctx context.Context, j *uiJob, base []byte) error {
	j.Redraw = nil
	if j.Kind != "screen" || j.Node == "" || j.Snapshot == "" || j.PendingSnapshot != "" || len(j.Retired) > 0 ||
		len(base) != sha256.Size || j.Capture.comparator == "" {
		return nil
	}
	var data, saved []byte
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT CASE WHEN prior_checked AND placement_ok AND interaction_ok AND visual_ok
 AND baseline_digest=$3 AND prior_source_commit<>'' AND snapshot=$4 AND capture IS NULL THEN prior_capture END,
 CASE WHEN prior_checked THEN comparisons END FROM ui_item_proofs WHERE repository_id=$1 AND item_key=$2`, j.repo, j.Key, base, j.Snapshot).Scan(&data, &saved)
	})
	if err != nil || len(data) == 0 {
		return err
	}
	var prior uiCapture
	var pairs []uiComparison
	if json.Unmarshal(data, &prior) != nil || json.Unmarshal(saved, &pairs) != nil || len(pairs) != 1 ||
		pairs[0].Version != j.Capture.comparator || pairs[0].Browser != sha256.Sum256(prior.Browser) {
		return nil
	}
	d := screenRedraw(prior, j.Capture)
	if d == nil {
		return nil
	}
	_, linked := j.Links[d.Layer]
	_, deferred := j.Deferred[d.Layer]
	if !linked && !deferred {
		d.baseline = pairs[0].Input
		j.Redraw = d
	}
	return nil
}
