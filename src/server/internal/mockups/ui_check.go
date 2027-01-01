package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type uiRegion struct {
	X, Y, W, H      int
	Element         string
	Scores          *pb.UiScores
	Browser, Design []byte
	// A picture supplies the element, so the comparators have nothing to measure. The lead decides.
	Picture bool
}
type uiCheck struct {
	Composition            *placementCounts
	composition            []byte
	replayed               bool
	links                  []uiLinkCheck
	comparisons            []uiComparison
	Missing                bool
	digest, validDigest    []byte
	Placement, Interaction bool
	Renders                [][]byte
	Regions                []uiRegion
	// The layer that breaks the placement, and the layers that are pictures instead of drawings.
	Problem, Pictures string
	// The state of the page, its masters and its link destinations in the drawing that was rendered.
	Proof   string
	blocked string
}

func frameLimitation(numbers []int) string {
	if len(numbers) == 0 {
		return ""
	}
	return "Studio blocked frame " + strings.ReplaceAll(frameNumbers(numbers), ",", ", frame ") + "."
}

type uiComparison struct {
	Strips  []byte `json:",omitempty"`
	Browser [32]byte
	Version string
	Input   [32]byte
	Regions []uiRegion
}

// Hash the exact inputs separately so a byte cannot move across a field
// boundary. The runner fingerprints the actual code on the live replay.
func comparisonInput(j *uiJob, design []byte) [32]byte {
	h := sha256.New()
	for _, data := range [][]byte{j.Capture.Browser, design, j.Capture.Spec, []byte(j.Kind)} {
		sum := sha256.Sum256(data)
		h.Write(sum[:])
	}
	return [32]byte(h.Sum(nil))
}

func (s *Service) compareUI(ctx context.Context, repo string, j *uiJob, raw []byte) (uiCheck, error) {
	var check uiCheck
	if json.Unmarshal(raw, &check) != nil {
		return check, errMachineReply
	}
	if check.Missing {
		check = uiCheck{Missing: true, Composition: &placementCounts{}}
	}
	if check.Composition != nil {
		var err error
		check.composition, err = captureEvidence(j.Key, &j.Capture, check.Composition)
		if err != nil || check.Missing {
			return check, err
		}
	}
	if check.Proof != "" && len(check.Proof) != hex.EncodedLen(sha256.Size) {
		return check, errMachineReply
	}
	check.Problem, check.Pictures = uiSentence(check.Problem), uiSentence(check.Pictures)
	if len(check.Renders) == 0 || len(check.Renders) > 2 || check.Placement && j.Kind == "component" && len(check.Renders) != 2 {
		return check, errMachineReply
	}
	check.Regions = nil
	var prior []uiComparison
	if j.Capture.comparator != "" {
		var saved []byte
		err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, "SELECT comparisons FROM ui_items WHERE repository_id=$1 AND item_key=$2", repo, j.Key).Scan(&saved)
		})
		if err != nil {
			return check, err
		}
		if json.Unmarshal(saved, &prior) != nil {
			prior = nil
		}
	}
	for index, design := range check.Renders {
		if !uiPNG(design) {
			return check, errMachineReply
		}
		pair := uiComparison{Input: comparisonInput(j, design), Browser: sha256.Sum256(j.Capture.Browser)}
		if index < len(prior) && prior[index].Version != "" && prior[index].Version == j.Capture.comparator && prior[index].Input == pair.Input {
			pair = prior[index]
		} else {
			var page, changed []byte
			if j.Kind == "screen" && j.Capture.comparator != "" {
				pixels := pair.renderedStrips(design)
				if check.Placement && check.Interaction && len(prior) == 1 && len(check.Renders) == 1 && prior[0].Version == j.Capture.comparator {
					page, changed = j.Redraw.crop(prior[0], pair, j.Capture.Browser, pixels)
				}
			}
			if page != nil {
				if err := s.compareUIPixels(ctx, j, &pair, page, changed, json.RawMessage(`{"t":"frame"}`)); err != nil {
					return check, err
				}
				// The reviewer needs original screen coordinates and layer names
				// whenever the local comparison finds a discrepancy.
				if pair.Version != j.Capture.comparator || len(pair.Regions) > 0 {
					pair.Regions = nil
				}
			}
			if pair.Regions == nil {
				if err := s.compareUIPixels(ctx, j, &pair, j.Capture.Browser, design, j.Capture.Spec); err != nil {
					return check, err
				}
			}
		}
		if pair.Regions == nil || len(pair.Regions) > 512 {
			return check, errMachineReply
		}
		check.comparisons = append(check.comparisons, pair)
		for _, r := range pair.Regions {
			if index == 1 {
				r.Element = "Instance · " + r.Element
			}
			check.Regions = append(check.Regions, r)
		}
	}
	return check, nil
}

func (s *Service) compareUIPixels(ctx context.Context, j *uiJob, pair *uiComparison, browser, design []byte, spec json.RawMessage) error {
	data, err := json.Marshal(map[string]any{"browser": browser, "design": design, "spec": spec, "kind": j.Kind})
	if err != nil {
		return err
	}
	return s.uiExchange(ctx, j.machine, &pb.HttpExchange{CompareUi: true}, data, pair)
}

// A sentence of the editor can name layers of the page.
func uiSentence(text string) string {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "")
	if len(text) > 1024 {
		text = strings.ToValidUTF8(text[:1024], "")
	}
	return text
}

// Two copies of this size fit into one answer to the agent.
const uiCropBytes = 16 << 10

// Keep full-size crops for identity and shrink only the copy sent to the agent, by no more than its
// size needs. Every pixel of the copy is the average of those that it stands for, so that a line of
// text or a thin border stays visible in it.
func uiCrop(data []byte, w, h int) ([]byte, error) {
	if !uiPNG(data) {
		return nil, errMachineReply
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil || src.Bounds().Dx() != w || src.Bounds().Dy() != h {
		return nil, errMachineReply
	}
	if len(data) <= uiCropBytes {
		return data, nil
	}
	scale := min(0.95, 1.5*math.Sqrt(uiCropBytes/float64(len(data))))
	for {
		dst := shrink(src, max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale)))
		var b bytes.Buffer
		if err = png.Encode(&b, dst); err != nil || b.Len() <= uiCropBytes {
			return b.Bytes(), err
		}
		scale *= 0.9
	}
}

func shrink(src image.Image, w, h int) image.Image {
	from := src.Bounds()
	all, ok := src.(*image.NRGBA)
	if !ok {
		all = image.NewNRGBA(from)
		draw.Draw(all, from, src, from.Min, draw.Src)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		top, bottom := y*from.Dy()/h, max((y+1)*from.Dy()/h, y*from.Dy()/h+1)
		for x := range w {
			left, right := x*from.Dx()/w, max((x+1)*from.Dx()/w, x*from.Dx()/w+1)
			var sum [4]int
			for v := top; v < bottom; v++ {
				for u := left; u < right; u++ {
					for c := range sum {
						sum[c] += int(all.Pix[v*all.Stride+u*4+c])
					}
				}
			}
			for c, value := range sum {
				dst.Pix[y*dst.Stride+x*4+c] = byte(value / ((bottom - top) * (right - left)))
			}
		}
	}
	return dst
}

// flaggedByAll tells whether all four measures mark a region. Only then the
// comparison itself calls it a defect. A lead decides every other region.
func flaggedByAll(s *pb.UiScores) bool {
	return s.GetTolerant() > 0 && s.GetPixelmatch() > 0 && s.GetSsim() > 0 && s.GetLocal() > 0
}

func (r uiRegion) evidence() (string, string, string, error) {
	if len(r.Element) == 0 || len(r.Element) > 512 || strings.ContainsRune(r.Element, 0) || r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X > 4096 || r.Y > 16384 || r.W > 4096 || r.H > 16384 || r.Scores == nil {
		return "", "", "", errMachineReply
	}
	count := 0
	for _, score := range []float64{r.Scores.Tolerant, r.Scores.Pixelmatch, r.Scores.Ssim, r.Scores.Local} {
		if score < 0 {
			return "", "", "", errMachineReply
		}
		if score > 0 {
			count++
		}
	}
	if count == 0 && !r.Picture {
		return "", "", "", errMachineReply
	}
	verdict := "review"
	if flaggedByAll(r.Scores) {
		verdict = "defect"
	}
	scores, err := json.Marshal(r.Scores)
	if err != nil {
		return "", "", "", err
	}
	hash := sha256.New()
	hash.Write(r.Browser)
	hash.Write(r.Design)
	hash.Write(scores)
	return hex.EncodeToString(hash.Sum(nil)), string(scores), verdict, nil
}

func (check *uiCheck) cacheData() (comparisons, links []byte, err error) {
	comparisons, err = json.Marshal(check.comparisons)
	if err != nil {
		return nil, nil, err
	}
	links, err = json.Marshal(check.links)
	return comparisons, links, err
}

func saveUICheck(ctx context.Context, tx *store.Tx, repo, key string, check uiCheck) error {
	// Keep the prior locations until the next comparison. A rerun is a fix
	// attempt only when an explained defect has different evidence.
	type location struct {
		element    string
		x, y, w, h int
	}
	type prior struct {
		hash, verdict, reason string
		rounds                int
	}
	previous := map[location]prior{}
	rows, err := tx.Query(ctx, `SELECT r.element,r.x,r.y,r.width,r.height,r.evidence_hash,e.verdict,e.reason,r.rounds FROM ui_regions r JOIN ui_evidence e ON e.repository_id=r.repository_id AND e.evidence_hash=r.evidence_hash WHERE r.repository_id=$1 AND r.item_key=$2`, repo, key)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l location
		var p prior
		if err = rows.Scan(&l.element, &l.x, &l.y, &l.w, &l.h, &p.hash, &p.verdict, &p.reason, &p.rounds); err != nil {
			rows.Close()
			return err
		}
		previous[l] = p
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM ui_regions WHERE repository_id=$1 AND item_key=$2", repo, key); err != nil {
		return err
	}
	// Reserve exact matches first. For a moved defect use the closest
	// unclaimed region of the same element, once, within a local repair.
	next := map[location]bool{}
	for _, r := range check.Regions {
		next[location{r.Element, r.X, r.Y, r.W, r.H}] = true
	}
	for _, r := range check.Regions {
		hash, scores, verdict, e := r.evidence()
		if e != nil {
			return e
		}
		browser, e := uiCrop(r.Browser, r.W, r.H)
		if e != nil {
			return e
		}
		design, e := uiCrop(r.Design, r.W, r.H)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO ui_evidence(repository_id,evidence_hash,verdict,scores,browser_crop,design_crop)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT(repository_id,evidence_hash) DO NOTHING`, repo, hash, verdict, scores, browser, design)
		if e != nil {
			return e
		}
		at := location{r.Element, r.X, r.Y, r.W, r.H}
		p, found := previous[at]
		if !found {
			best := int64(1 << 62)
			ambiguous := false
			var closest location
			for old, candidate := range previous {
				if next[old] || old.element != r.Element {
					continue
				}
				dx, dy := int64(old.x-r.X), int64(old.y-r.Y)
				dist := dx*dx + dy*dy
				radius := int64(max(12, old.w, old.h, r.W, r.H))
				if dist > radius*radius || dist > best {
					continue
				}
				if dist == best {
					ambiguous = true
					continue
				}
				best, closest, p, ambiguous = dist, old, candidate, false
			}
			if ambiguous {
				p = prior{}
			} else {
				delete(previous, closest)
			}
		}
		rounds := 0
		if p.hash == hash {
			rounds = p.rounds
		} else if p.verdict == "defect" && p.reason != "" {
			rounds = min(3, p.rounds+1)
		}
		_, e = tx.Exec(ctx, `INSERT INTO ui_regions(repository_id,item_key,element,x,y,width,height,evidence_hash,rounds)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, repo, key, r.Element, r.X, r.Y, r.W, r.H, hash, rounds)
		if e != nil {
			return e
		}
	}
	saved, links, err := check.cacheData()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET placement_ok=$3,interaction_ok=$4,checked=true,checked_digest=$5,valid_digest=$11,placement_problem=$6,picture_layers=$7,blocked_frames=$8,comparisons=$9,link_checks=$10,checked_proof=$12,composition=COALESCE($13,composition),blocked_composition=CASE WHEN $14 THEN NULL ELSE blocked_composition END WHERE repository_id=$1 AND item_key=$2`, repo, key, check.Placement, check.Interaction, check.digest, check.Problem, check.Pictures, check.blocked, saved, links, check.validDigest, check.Proof, check.composition, check.replayed)
	if err != nil {
		return err
	}
	if check.Missing {
		_, err = tx.Exec(ctx, "UPDATE ui_items SET visual_ok=false WHERE repository_id=$1 AND item_key=$2", repo, key)
		return err
	}
	if err := refreshUIVisual(ctx, tx, repo, key); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE ui_items SET prior_checked=false,prior_capture=NULL,prior_digest=NULL,prior_source_commit='' WHERE repository_id=$1 AND item_key=$2 AND prior_capture IS NOT NULL AND checked AND placement_ok AND interaction_ok AND visual_ok`, repo, key)
	return err
}

func refreshUIVisual(ctx context.Context, tx *store.Tx, repo, key string) error {
	var j uiJob
	j.Key = key
	var keys []byte
	err := tx.QueryRow(ctx, `UPDATE ui_items SET visual_ok=NOT EXISTS (
 SELECT 1 FROM ui_regions r JOIN ui_evidence e ON r.repository_id=e.repository_id AND r.evidence_hash=e.evidence_hash
 WHERE r.repository_id=$1 AND r.item_key=$2 AND e.verdict IN ('review','defect'))
 WHERE repository_id=$1 AND item_key=$2 AND checked
    RETURNING inventory_project,design_path,CASE WHEN route='' AND visual_ok AND placement_ok AND interaction_ok THEN definition_keys END`, repo, key).Scan(&j.project, &j.Path, &keys)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || len(keys) == 0 {
		return err
	}
	if json.Unmarshal(keys, &j.Capture.Defines) != nil {
		return errMachineReply
	}
	return invalidateWatches(ctx, tx, repo, &j)
}

var uiVerdicts = map[string]pb.UiVerdict{"review": pb.UiVerdict_UI_VERDICT_REVIEW, "defect": pb.UiVerdict_UI_VERDICT_DEFECT, "override": pb.UiVerdict_UI_VERDICT_OVERRIDE, "false_positive": pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE}

func uiPage(ctx context.Context, tx *store.Tx, repo, key string, offset uint32) (*pb.CallToolResponse, error) {
	result := &pb.CheckUiItemResult{}
	var problem, pictures, blocked, name, state string
	var data []byte
	err := tx.QueryRow(ctx, "SELECT placement_ok,interaction_ok,visual_ok,placement_problem,picture_layers,blocked_frames,component_name||route,state,link_checks FROM ui_items WHERE repository_id=$1 AND item_key=$2 AND checked", repo, key).Scan(&result.PlacementOk, &result.InteractionOk, &result.VisualOk, &problem, &pictures, &blocked, &name, &state, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return toolRefusal(errInvalid)
	}
	if err != nil {
		return nil, err
	}
	if blocked != "" {
		result.Problems = append(result.Problems, name+" · "+state+" — "+blocked+" This is a known limitation. Check the rest of the state.")
	}
	if !result.PlacementOk {
		result.Problems = append(result.Problems, strings.TrimSpace("The frame, dimensions or component placements differ from the capture. "+problem))
	}
	if pictures != "" {
		result.Problems = append(result.Problems, pictures)
	}
	var links []uiLinkCheck
	if len(data) > 0 && json.Unmarshal(data, &links) != nil {
		return nil, errUIScope
	}
	if !result.InteractionOk && len(links) == 0 {
		result.Problems = append(result.Problems, "The preview state, click destination or prototype links differ from the recording.")
	}
	// Report failures first so even a long list of passing links cannot
	// displace the reason from the first page. Continue with paired crops.
	var pos uint32
	for _, failures := range []bool{true, false} {
		for _, link := range links {
			text, field := link.AddressOnly, &result.AddressOnly
			if failures {
				text, field = link.Problem, &result.Problems
			}
			if text == "" {
				continue
			}
			if pos >= offset {
				if proto.Size(result)+len(text) > 40<<10 {
					result.NextOffset = proto.Uint32(pos)
					return &pb.CallToolResponse{Result: &pb.CallToolResponse_CheckUiItem{CheckUiItem: result}}, nil
				}
				*field = append(*field, text)
			}
			pos++
		}
	}
	rows, err := tx.Query(ctx, `SELECT r.evidence_hash,r.element,r.x,r.y,r.width,r.height,r.rounds,e.browser_crop,e.design_crop,e.scores,e.verdict,e.reason
 FROM ui_regions r JOIN ui_evidence e ON e.repository_id=r.repository_id AND e.evidence_hash=r.evidence_hash
 WHERE r.repository_id=$1 AND r.item_key=$2 ORDER BY r.evidence_hash,r.rounds,r.y,r.x,r.element`, repo, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		row := &pb.UiReviewEntry{Scores: &pb.UiScores{}}
		var scores, verdict string
		if err := rows.Scan(&row.EvidenceHash, &row.Element, &row.X, &row.Y, &row.Width, &row.Height, &row.Rounds, &row.BrowserPng, &row.DesignPng, &scores, &verdict, &row.Reason); err != nil {
			return nil, err
		}
		if row.EvidenceHash == last {
			continue
		}
		last = row.EvidenceHash
		if pos < offset {
			pos++
			continue
		}
		if err := json.Unmarshal([]byte(scores), row.Scores); err != nil {
			return nil, err
		}
		row.Verdict = uiVerdicts[verdict]
		if proto.Size(result)+proto.Size(row) > 44<<10 {
			result.NextOffset = proto.Uint32(pos)
			break
		}
		result.Entries = append(result.Entries, row)
		pos++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &pb.CallToolResponse{Result: &pb.CallToolResponse_CheckUiItem{CheckUiItem: result}}, nil
}

func decideUI(ctx context.Context, tx *store.Tx, repo, project string, extras *web.ImportExtras, req *pb.DecideUiRegionRequest) (*pb.CallToolResponse, error) {
	reason := strings.TrimSpace(req.Reason)
	if len(req.EvidenceHash) != 64 || reason == "" || len(reason) > 1024 || strings.ContainsRune(reason, 0) {
		return toolRefusal(errInvalid)
	}
	rows, err := tx.Query(ctx, `SELECT i.item_key,i.cell,i.source_path,r.rounds,e.verdict,e.reason,e.scores
 FROM ui_regions r JOIN ui_evidence e ON r.repository_id=e.repository_id AND r.evidence_hash=e.evidence_hash
 JOIN ui_items i ON i.repository_id=r.repository_id AND i.item_key=r.item_key
 WHERE r.repository_id=$1 AND r.evidence_hash=$2 AND i.checked AND i.inventory_project=$3`, repo, req.EvidenceHash, project)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	var count uint32
	var verdict, oldReason, scores string
	rounds := 3
	for rows.Next() {
		var key, cell, source string
		var n int
		if err = rows.Scan(&key, &cell, &source, &n, &verdict, &oldReason, &scores); err != nil {
			rows.Close()
			return nil, err
		}
		if !selectedUI(extras, cell, source) {
			continue
		}
		count++
		keys[key] = true
		rounds = min(rounds, n)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if count == 0 {
		return toolRefusal(errInvalid)
	}
	next := ""
	switch req.Verdict {
	case pb.UiVerdict_UI_VERDICT_FALSE_POSITIVE:
		// Any lead of the import may correct an explained defect, because the team that
		// wrote it may be gone. A defect that all measures found stays.
		var measured pb.UiScores
		if err = json.Unmarshal([]byte(scores), &measured); err != nil {
			return nil, err
		}
		if verdict == "review" || verdict == "defect" && !flaggedByAll(&measured) {
			next = "false_positive"
		}
	case pb.UiVerdict_UI_VERDICT_DEFECT:
		if verdict == "review" || verdict == "defect" && oldReason == "" {
			next = "defect"
		}
	case pb.UiVerdict_UI_VERDICT_OVERRIDE:
		if rounds == 3 && verdict == "defect" && oldReason != "" {
			next = "override"
		}
	}
	if next == "" {
		return toolRefusal(errInvalid)
	}
	err = tx.QueryRow(ctx, `UPDATE ui_evidence SET verdict=$3,reason=$4 WHERE repository_id=$1 AND evidence_hash=$2 AND verdict=$5 AND reason=$6 RETURNING verdict`, repo, req.EvidenceHash, next, reason, verdict, oldReason).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		return toolRefusal(errInvalid)
	}
	if err != nil {
		return nil, err
	}
	for key := range keys {
		if err = refreshUIVisual(ctx, tx, repo, key); err != nil {
			return nil, err
		}
	}
	return &pb.CallToolResponse{Result: &pb.CallToolResponse_DecideUiRegion{DecideUiRegion: &pb.DecideUiRegionResult{Locations: count, Verdict: req.Verdict}}}, nil
}

type uiReplay struct {
	capture uiCapture
	err     error
}

func (s *Service) replayUI(ctx context.Context, j *uiJob) uiReplay {
	var r uiReplay
	r.err = s.uiExchange(ctx, j.machine, &pb.HttpExchange{PreviewId: j.Capture.Preview, ComponentCapture: j.Kind == "component", Capture: j.Capture.Script, ItemKey: j.Key}, j.inventory, &r.capture)
	return r
}

type checkOrigin struct {
	redraw  *uiRedraw
	publish func() error
	locked  bool
	list    string
	index   int
	replay  *uiReplay
	slots   chan struct{}
}

func (s *Service) finishUICheck(ctx context.Context, c caller, role string, req *pb.CallToolRequest, j *uiJob, base, raw []byte, origin checkOrigin) (*pb.CallToolResponse, error) {
	// A replacement preview after integration supplies the comparison pixels
	// too. Keep the original plan untouched for the final authorization.
	comparison := *j
	var live uiCapture
	var rendered struct {
		Interaction bool
		Error       string
	}
	if json.Unmarshal(raw, &rendered) != nil {
		return toolRefusal(errMachineReply)
	}
	if rendered.Error != "" {
		return previewUnavailable(uiSentence(rendered.Error)), nil
	}
	replacement := req.GetCheckUiItem().GetPreviewId() != ""
	// The current preview replay also attests to the comparator version.
	// Without a version, both renders are always compared.
	if replacement || rendered.Interaction {
		if origin.replay == nil {
			if origin.slots != nil {
				origin.slots <- struct{}{}
			}
			r := s.replayUI(ctx, j)
			if origin.slots != nil {
				<-origin.slots
			}
			origin.replay = &r
		}
		if origin.replay.err != nil {
			return uiWorkRefusal(origin.replay.err)
		}
		live = origin.replay.capture
		if live.Blocked {
			if len(live.Questions) > 0 {
				if err := s.recordMappingQuestions(ctx, c, role, req, j, &live); err != nil {
					return uiWorkRefusal(err)
				}
			}
			return uiWorkRefusal(j.useCapture(&live))
		}
		if sameNavigation(j.Capture.Script, live.Script) && !proto.Equal(live.Script, j.Capture.Script) {
			return previewUnavailable("The checked component placements changed. Recapture the item with the current components."), nil
		}
		if !uiPNG(live.Browser) || !proto.Equal(live.Script, j.Capture.Script) || len(live.Spec) == 0 {
			return toolRefusal(errMachineReply)
		}
		if sameCaptureField(j.Capture.Spec, live.Spec) && (replacement || bytes.Equal(live.Browser, j.Capture.Browser)) {
			comparison.Capture.comparator = live.comparator
			comparison.Redraw = origin.redraw
		}
	}
	if replacement {
		comparison.Capture.Browser = live.Browser
		comparison.Capture.BlockedFrames = live.BlockedFrames
	}
	check, err := s.compareUI(ctx, c.repositoryID, &comparison, raw)
	if err != nil {
		return uiWorkRefusal(err)
	}
	check.digest = base
	check.blocked = frameLimitation(comparison.Capture.BlockedFrames)
	if check.Interaction {
		check.Interaction, check.links, err = s.uiInteractions(ctx, j, live, origin.slots)
		if err != nil {
			return uiWorkRefusal(err)
		}
	}
	// Publish only after rechecking the drawing under the save lock.
	// A list that has yielded twice already holds it for the entire turn.
	if origin.list != "" && !origin.locked {
		if err := origin.publish(); err != nil {
			return nil, err
		}
	} else if origin.list == "" {
		unlock, err := s.lockUI(ctx, j)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	current, err := s.uiFileDigest(ctx, j)
	if err != nil {
		return uiWorkRefusal(err)
	}
	changed := !bytes.Equal(base, current)
	if changed && (origin.list == "" || origin.locked) {
		return pencilRefusal(errPencilChanged)
	}
	var reply *pb.CallToolResponse
	err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		fresh, e := toolCaller(ctx, tx, c.machine, c.agent)
		if e != nil || fresh != c {
			return errUIScope
		}
		if stopping, e := agents.Stopping(ctx, tx, c.machine, c.agent, req.StartId); e != nil {
			return e
		} else if stopping {
			return errUIStopping
		}
		if origin.list != "" && !origin.locked {
			// While this check ran, only saves that proved the page unchanged
			// could move valid_digest from the rendered file to the current one.
			var valid bool
			if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ui_item_proofs
 WHERE repository_id=$1 AND item_key=$2 AND NOT checked AND checked_digest=$3 AND current_digest=$4)`, c.repositoryID, j.Key, base, current).Scan(&valid); e != nil {
				return e
			}
			changed = !valid
		}
		if changed {
			// Store only reusable inputs and results, never a verdict or a
			// list receipt for a stale drawing. Their hashes are checked again
			// against the next render, live capture, launch and destinations.
			comparisons, links, e := check.cacheData()
			if e != nil {
				return e
			}
			_, e = tx.Exec(ctx, `UPDATE ui_items SET comparisons=$3,link_checks=$4
                WHERE repository_id=$1 AND item_key=$2 AND inventory_project=$5 AND NOT checked`, c.repositoryID, j.Key, comparisons, links, c.projectID)
			return e
		}
		again, e := uiPlan(ctx, tx, c, role, req)
		if e == errUIMaster {
			return e
		}
		if e != nil || !sameUIPlan(again, j) {
			return errUIScope
		}
		check.validDigest = current
		check.replayed = origin.replay != nil
		if e = saveUICheck(ctx, tx, c.repositoryID, j.Key, check); e != nil {
			return e
		}
		reply, e = uiPage(ctx, tx, c.repositoryID, j.Key, 0)
		if e == nil && origin.list != "" {
			data, _ := json.Marshal(uiResult(j.Key, reply))
			_, e = tx.Exec(ctx, "INSERT INTO ui_list_results(list_id,ordinal,answer) VALUES ($1,$2,$3)", origin.list, origin.index, data)
		}
		return e
	})
	if changed {
		if err != nil {
			return nil, err
		}
		return nil, errUIRecheck
	}
	if err != nil {
		return uiRefusal(err)
	}
	return reply, nil
}

// A lost runner or a busy editor says nothing about the drawing. Only its bytes, or the answer that
// it is gone, can show that a check no longer holds.
func drawingKnown(err error) bool { return err == nil || errors.Is(err, errNoDesign) }

// A check is bound to the entire document. In particular an editor change to
// a master invalidates every screen that could still be using its old result.
func (s *Service) invalidateUI(ctx context.Context, c caller, role string, req *pb.CallToolRequest, j *uiJob, digest []byte) error {
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		now, e := uiPlan(ctx, tx, c, role, req)
		if e == errUIMaster {
			return e
		}
		if e != nil || !sameUIPlan(now, j) {
			return errUIScope
		}
		_, e = tx.Exec(ctx, `UPDATE ui_items AS i SET
 checked=p.checked AND p.current_digest IS NOT NULL AND p.current_digest IS NOT DISTINCT FROM $3,
 valid_digest=CASE WHEN p.current_digest=$3 THEN p.valid_digest END,
 prior_digest=CASE WHEN p.baseline_digest=$3 THEN p.prior_digest END
 FROM ui_item_proofs p
 WHERE i.repository_id=$1 AND i.design_path=$2 AND p.repository_id=i.repository_id AND p.item_key=i.item_key
 AND (((p.checked OR p.valid_digest IS NOT NULL) AND (p.current_digest IS NULL OR p.current_digest IS DISTINCT FROM $3))
 OR (p.prior_digest IS NOT NULL AND (p.baseline_digest IS NULL OR p.baseline_digest IS DISTINCT FROM $3)))`, c.repositoryID, j.Path, digest)
		return e
	})
}
