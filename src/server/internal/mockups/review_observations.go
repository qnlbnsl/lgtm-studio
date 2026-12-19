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
func observedOutcome(report []byte, clicks int) string {
	var v struct {
		Before, After json.RawMessage
		Completed     int
		Changes       []bool
		Errors        []string
		LoadFailure   *json.RawMessage
	}
	if json.Unmarshal(report, &v) != nil || v.LoadFailure != nil || len(v.Errors) > 0 || v.Completed != clicks {
		return "failed"
	}
	type snapshot struct {
		Elements int
		Text     string
		Controls []string
	}
	visible := func(view snapshot) bool {
		return view.Elements > 0 && (strings.TrimSpace(view.Text) != "" || len(view.Controls) > 0)
	}
	var view snapshot
	if json.Unmarshal(v.Before, &view) != nil || !visible(view) {
		return "failed"
	}
	if clicks == 0 {
		for _, control := range view.Controls {
			if !strings.HasSuffix(control, " disabled") && (strings.HasPrefix(control, "button ") || strings.HasPrefix(control, "summary ") || strings.HasPrefix(control, "a ")) {
				return "interactive"
			}
		}
		return "viewed"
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
				return "unchanged"
			}
		}
	} else if clicks != 1 || bytes.Equal(v.Before, v.After) {
		return "unchanged"
	}
	return "changed"
}

// The browser runs outside the original transaction. Recheck the assignment,
// turn and revision before saving a late result. Only an assigned reviewer
// can write proof. A team checking its own preview cannot satisfy the gate.
func (s *Service) savePreviewObservation(ctx context.Context, key previewAttempt, t target, req *linkv1.ReadDesignRecordRequest, report []byte) error {
	return s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var id string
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
		_, err := tx.Exec(ctx, `INSERT INTO import_preview_observations
 (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome)
 SELECT sprint_id,submission,scope_sha256,$3,$4,$5,$6,worker_id,$7,$8,$9 FROM import_reviews WHERE worker_id=$1 AND sprint_id=$2
 ON CONFLICT (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,action_sha256) DO UPDATE
 SET worker_id=excluded.worker_id,observation_sha256=excluded.observation_sha256,outcome=excluded.outcome
 WHERE excluded.outcome<>'failed' OR import_preview_observations.outcome='failed'`, key.agent, id, key.revision, target, req.GetState(), viewport, oh[:], ah[:], observedOutcome(report, len(req.Clicks)))
		return err
	})
}
