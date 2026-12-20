package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Only the isolated browser supplies this report. Keep digests instead of
// page text, credentials, user-entered values or the frame capability.
func previewOutcome(report []byte, clicks int, goal string, screenshot bool) string {
	var v struct {
		Before, After                                    json.RawMessage
		Completed                                        int
		Changes                                          []bool
		Errors                                           []string
		ConsoleError, RecoveredAutofocus, RuntimeFailure bool
		LoadFailure                                      *json.RawMessage
	}
	if json.Unmarshal(report, &v) != nil {
		return "failed"
	}
	if v.RuntimeFailure {
		return "runtime-failure"
	}
	if v.LoadFailure != nil || len(v.Errors) > 0 || v.Completed != clicks {
		return "failed"
	}
	// Browser exceptions and policy failures above are always blocking.
	// Console diagnostics are still visible to the independent reviewer.
	// Preserve already agreed strict checks, including the narrow owner
	// exception for a recovered autofocus inside the saved frame.
	prefix := ""
	if v.ConsoleError {
		lower := strings.ToLower(goal)
		strict := strings.Contains(lower, "[console:strict]") || strings.Contains(lower, "without console errors") ||
			strings.Contains(lower, "no console errors") || strings.Contains(lower, "zero console errors") || strings.Contains(lower, "clean console")
		exception := !strings.Contains(lower, "[console:strict]") && v.RecoveredAutofocus && clicks > 0 && strings.Contains(lower, "blocked autofocusing on a <input> element in a cross-origin subframe") && strings.Contains(lower, "does not count as a console error")
		if strict && !exception {
			return "strict-console"
		}
		prefix = "diagnostic:"
	}
	type snapshot struct {
		Media  struct{ Kind, Pixels string }
		Frames *struct {
			Visible, Populated int
			Incomplete         bool
		}
		Elements int
		Text     string
		Controls []string
	}
	visible := func(view snapshot) bool {
		frames := view.Frames
		if frames != nil && (frames.Incomplete || frames.Visible != frames.Populated) {
			return false
		}
		return view.Elements > 0 && (frames != nil && frames.Populated > 0 || strings.TrimSpace(view.Text) != "" || len(view.Controls) > 0 ||
			screenshot && (view.Media.Kind == "canvas" || view.Media.Kind == "video") && len(view.Media.Pixels) == 16)
	}
	var view snapshot
	if json.Unmarshal(v.Before, &view) != nil {
		return "failed"
	}
	if !screenshot && !visible(view) && view.Media.Pixels != "" {
		return "needs-image"
	}
	if !visible(view) {
		return "failed"
	}
	if clicks == 0 {
		for _, control := range view.Controls {
			if !strings.HasSuffix(control, " disabled") && (strings.HasPrefix(control, "button ") || strings.HasPrefix(control, "summary ") || strings.HasPrefix(control, "a ")) {
				return prefix + "interactive"
			}
		}
		return prefix + "viewed"
	}
	var after snapshot
	if json.Unmarshal(v.After, &after) != nil || !visible(after) {
		return "failed"
	}
	if len(v.Changes) > 0 {
		if len(v.Changes) != clicks {
			return "failed"
		}
		for _, changed := range v.Changes {
			if !changed {
				return prefix + "unchanged"
			}
		}
	} else if clicks != 1 || bytes.Equal(v.Before, v.After) {
		return prefix + "unchanged"
	}
	return prefix + "changed"
}

// The browser runs outside the original transaction. Recheck the assignment,
// turn and revision before saving a late result. Only an assigned reviewer
// can write proof. A team checking its own preview cannot satisfy the gate.
func (s *Service) savePreviewObservation(ctx context.Context, key previewAttempt, t target, req *linkv1.ReadDesignRecordRequest, report []byte, imagePresent bool) (string, error) {
	var outcome string
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var id, goal string
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT r.sprint_id FROM import_reviews r
 JOIN sprints sp ON sp.id=r.sprint_id JOIN agents a ON a.id=r.worker_id
 WHERE r.worker_id=$1 AND sp.project_id=$2 AND sp.phase_id='verify' AND a.active_turn=$3
 AND a.project_id=sp.project_id AND a.role='reviewer' AND a.state='working'
 AND (SELECT max(revision) FROM mockup_revisions WHERE scope=$4)=$5),'')`, key.agent, t.projectID, key.turn, t.key(), key.revision).Scan(&id); err != nil || id == "" {
			return err
		}
		if report == nil {
			block := 1
			if s.options.ReviewBrowserURL == "" || s.options.Display == nil {
				block = 2
			}
			_, err := tx.Exec(ctx, "UPDATE import_reviews SET browser_blocked=$3 WHERE worker_id=$1 AND sprint_id=$2", key.agent, id, block)
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT goal FROM sprints WHERE id=$1", id).Scan(&goal); err != nil {
			return err
		}
		target := "screen:" + req.GetScreenId()
		if req.GetComponentId() != "" {
			target = "demo:" + req.GetComponentId()
		}
		viewport := "desktop"
		if req.GetViewport() == "phone" {
			viewport = "phone"
		}
		actions, _ := json.Marshal(append([]string{}, req.Clicks...))
		ah, oh := sha256.Sum256(actions), sha256.Sum256(report)
		outcome = previewOutcome(report, len(req.Clicks), goal, imagePresent)
		_, err := tx.Exec(ctx, `INSERT INTO import_preview_observations
 (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome)
 SELECT sprint_id,submission,scope_sha256,$3,$4,$5,$6,worker_id,$7,$8,$9 FROM import_reviews WHERE worker_id=$1 AND sprint_id=$2
 ON CONFLICT (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,action_sha256) DO UPDATE
 SET worker_id=excluded.worker_id,observation_sha256=excluded.observation_sha256,outcome=excluded.outcome
 WHERE excluded.outcome IN ('strict-console','runtime-failure') OR (import_preview_observations.outcome NOT IN ('strict-console','runtime-failure')
 AND (excluded.outcome NOT IN ('failed','needs-image') OR import_preview_observations.outcome IN ('failed','needs-image')))`, key.agent, id, key.revision, target, req.GetState(), viewport, oh[:], ah[:], outcome)
		return err
	})
	return outcome, err
}
