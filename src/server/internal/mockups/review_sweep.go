package mockups

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"strings"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

type linkAudit struct {
	Total       *int     `json:"total"`
	Checked     *int     `json:"checked"`
	Changed     *bool    `json:"changed"`
	Controls    []string `json:"controls,omitempty"`
	External    int      `json:"external,omitempty"`
	Covered     int      `json:"covered,omitempty"`
	Downloads   int      `json:"downloads,omitempty"`
	Unavailable []string `json:"unavailable,omitempty"`
	Addresses   []string `json:"addresses,omitempty"`
	Next        int      `json:"next,omitempty"`
	Manifest    string   `json:"manifest,omitempty"`
}

type sweepReport struct {
	Audit   linkAudit `json:"audit"`
	Picture struct {
		Pane     int     `json:"pane"`
		Panes    int     `json:"panes"`
		Layout   string  `json:"layout,omitempty"`
		NextPane int     `json:"nextPane,omitempty"`
		Scroll   int     `json:"scroll"`
		Viewport int     `json:"viewport"`
		Height   int     `json:"height"`
		Scale    float64 `json:"scale"`
		Next     int     `json:"next,omitempty"`
	} `json:"picture"`
	Errors      []string `json:"errors,omitempty"`
	Diagnostics []string `json:"diagnostics,omitempty"`
}

func (r sweepReport) more() bool {
	return r.Picture.Next != 0 || r.Picture.NextPane != 0 || r.Audit.Next != 0
}

// Sign each continuation only after completing the previous portion. A
// caller cannot jump past an unchecked link or the top of a tall page.
type sweepPosition struct {
	Page, Pane, Scroll, Offset int
	Layout                     string
	Manifest                   string
}

func (s *Service) signPosition(scope, body string) string {
	mac := hmac.New(sha256.New, []byte(s.sweepKey))
	fmt.Fprintf(mac, "%s/%s", scope, body)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) sweepCursor(scope string, pos sweepPosition) string {
	data, _ := json.Marshal(pos)
	body := base64.RawURLEncoding.EncodeToString(data)
	return body + "." + s.signPosition(scope, body)
}

func (s *Service) sweepStart(scope, cursor string) (sweepPosition, bool) {
	var pos sweepPosition
	if cursor == "" {
		return pos, true
	}
	body, sig, ok := strings.Cut(cursor, ".")
	if !ok || !hmac.Equal([]byte(s.signPosition(scope, body)), []byte(sig)) {
		return pos, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(raw, &pos) != nil {
		return pos, false
	}
	return pos, true
}

// Every slice must have a picture. Only the final link segment certifies
// the state. Navigation never establishes a working non-link interaction.
func sweepOutcome(report []byte, imagePresent bool, outcome, cursor string) string {
	if outcome == "strict-console" || outcome == "runtime-failure" || outcome == "failed" {
		return outcome
	}
	var r sweepReport
	var pos sweepPosition
	if !imagePresent || json.Unmarshal(report, &r) != nil || cursor != "" && json.Unmarshal([]byte(cursor), &pos) != nil {
		return "failed"
	}
	p := r.Picture
	if p.Scale < 0.5 || p.Scale > 1 || p.Scroll < 0 || p.Viewport <= 0 || p.Height <= 0 {
		return "failed"
	}
	if p.Pane != pos.Pane || p.Scroll > pos.Scroll+1 || pos.Layout != "" && p.Layout != pos.Layout {
		return "failed"
	}
	if p.Panes > 0 && (p.Pane >= p.Panes || len(p.Layout) != 64) {
		return "failed"
	}
	if p.NextPane != 0 {
		if p.NextPane != p.Pane+1 || p.NextPane >= p.Panes || p.Next != 0 || p.Scroll+p.Viewport < p.Height-1 || pos.Offset != 0 {
			return "failed"
		}
	} else if p.Next != 0 {
		if p.Next <= pos.Scroll || p.Next > p.Scroll+p.Viewport || pos.Offset != 0 {
			return "failed"
		}
	} else {
		a := r.Audit
		if p.Pane+1 < p.Panes || p.Scroll+p.Viewport < p.Height-1 || a.Total == nil || a.Checked == nil || a.Changed == nil || *a.Checked < 0 || a.External < 0 || a.Covered < 0 || *a.Changed && *a.Checked == 0 {
			return "failed"
		}
		end := *a.Total
		if a.Next != 0 {
			if len(a.Manifest) != 64 || a.Next <= pos.Offset || a.Next >= *a.Total {
				return "failed"
			}
			end = a.Next
		}
		if pos.Offset+*a.Checked+a.External+a.Covered != end {
			return "failed"
		}
	}
	for _, kind := range []string{"interactive", "viewed"} {
		if prefix, ok := strings.CutSuffix(outcome, kind); ok {
			if len(r.Audit.Controls) > 0 {
				return prefix + "interactive"
			}
			return prefix + "viewed"
		}
	}
	return "failed"
}

func (s *Service) reviewSweep(ctx context.Context, q querier, c caller, cursor string) (*pb.CallToolResponse, error) {
	saved, err := selectMock(ctx, q, c.key(), "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return toolRefusal(errMissingPath)
	}
	if err != nil {
		return nil, err
	}
	if !fullCommit(saved.record.Commit) {
		return toolRefusal(errInvalid)
	}
	targets, token, turn, err := board.ReviewTargets(ctx, q, c.projectID, c.agent, saved.number)
	if errors.Is(err, pgx.ErrNoRows) {
		return previewUnavailable("This assignment no longer matches the submitted mockups. Request a fresh review."), nil
	}
	if err != nil {
		return nil, err
	}
	pos, ok := s.sweepStart(token, cursor)
	if !ok || cursor != "" && pos.Page >= len(targets) {
		return previewUnavailable("The submitted revision, sweep targets or cursor changed. Restart preview_review without a cursor."), nil
	}
	if cursor == "" {
		for pos.Page < len(targets) && targets[pos.Page].Completed {
			pos.Page++
		}
	}
	if pos.Page == len(targets) {
		return previewUnavailable("No fresh sweep observations are required. Use kind preview for any remaining interactions."), nil
	}
	saved.place, err = previewCheckout(ctx, q, c.projectID, saved.place)
	if err != nil {
		return nil, err
	}
	saved.reviewing = true
	key := previewAttempt{c.agent, turn, saved.number}
	return link.PreparePreview(ctx, func(ctx context.Context) (*pb.CallToolResponse, error) {
		page := targets[pos.Page]
		raw, _ := json.Marshal(pos)
		req := &pb.ReadDesignRecordRequest{Kind: "preview_review", Viewport: &page.Viewport, Screenshot: true, Cursor: new(string(raw))}
		if screen, ok := strings.CutPrefix(page.Target, "screen:"); ok {
			req.ScreenId = &screen
			if page.State != "" {
				req.State = &page.State
			}
		} else {
			req.ComponentId = new(strings.TrimPrefix(page.Target, "demo:"))
		}
		reply, err := s.inspectSavedPreview(ctx, key, c.target, req, page.Entry, saved)
		if err != nil || reply.GetRefusal() != nil {
			return reply, err
		}
		record := reply.GetReadDesignRecord()
		var result struct {
			Observation string
			Browser     sweepReport
		}
		if err := json.Unmarshal([]byte(record.Fragment), &result); err != nil {
			return nil, err
		}
		report := result.Browser
		next := sweepPosition{Page: pos.Page + 1}
		if report.more() && (strings.HasSuffix(result.Observation, "viewed") || strings.HasSuffix(result.Observation, "interactive")) {
			next = pos
			next.Layout = report.Picture.Layout
			if report.Picture.NextPane > 0 {
				next.Pane = report.Picture.NextPane
				next.Scroll = 0
			} else if report.Picture.Next > 0 {
				next.Scroll = report.Picture.Next
			} else {
				next.Offset = report.Audit.Next
				next.Manifest = report.Audit.Manifest
			}
			result.Observation = "partial"
		}
		for next.Page < len(targets) && next.Page > pos.Page && targets[next.Page].Completed {
			next.Page++
		}
		if next.Page < len(targets) {
			record.NextCursor = new(s.sweepCursor(token, next))
		}
		data, _ := json.Marshal(map[string]any{"commit": saved.record.Commit, "total": len(targets), "first": pos.Page + 1, "pages": []any{map[string]any{
			"target": page.Target, "state": page.State, "viewport": page.Viewport, "observation": result.Observation,
			"picture": report.Picture, "audit": report.Audit, "errors": report.Errors, "diagnostics": report.Diagnostics,
		}}})
		if len(data) > recordPageBytes {
			return toolRefusal(errInvalid)
		}
		record.Fragment = string(data)
		return reply, nil
	})
}

// Bound decoding to the dimensions of the desktop and phone viewports.
func sweepPicture(data []byte) (image.Image, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 1440 || cfg.Height > 950 {
		return nil, errInvalid
	}
	return jpeg.Decode(bytes.NewReader(data))
}
