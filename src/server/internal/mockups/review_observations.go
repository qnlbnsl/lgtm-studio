package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Frame numbers are one-based positions in the document. Keep addresses and
// page-supplied labels out of the observation ledger and the import results.
func frameNumbers(numbers []int) string {
	numbers = slices.Clone(numbers)
	slices.Sort(numbers)
	var parts []string
	for _, n := range slices.Compact(numbers) {
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, ",")
}

// Only the isolated browser supplies this report. Keep digests instead of
// page text, credentials, user-entered values or the frame capability.
func previewOutcome(report []byte, clicks int, goal string, screenshot bool) string {
	var v struct {
		Before, After                                          json.RawMessage
		Frames                                                 struct{ Blocked []int }
		Completed                                              int
		Changes                                                []bool
		Errors                                                 []string
		ConsoleError, RuntimeFailure, BlockedRequest, LinkOnly bool
		LoadFailure                                            *struct{ Status int }
	}
	if json.Unmarshal(report, &v) != nil {
		return "failed"
	}
	if v.BlockedRequest {
		return "runtime-failure"
	}
	// A transient outage can also cause an exception. Preserve a
	// permanent failure (for example a missing script) on this revision.
	if f := v.LoadFailure; f != nil && (f.Status == 0 || f.Status >= 500 && f.Status < 600) {
		return "failed"
	}
	if v.RuntimeFailure {
		return "runtime-failure"
	}
	if v.LoadFailure != nil || len(v.Errors) > 0 || v.Completed != clicks {
		return "failed"
	}
	// Only the agreed machine tag makes console output a hard gate. A
	// reviewer evaluates prose checks and their exceptions in context.
	// A diagnostic still needs the same rendering and interaction proof.
	prefix := ""
	if v.ConsoleError {
		if strings.Contains(strings.ToLower(goal), "[console:strict]") {
			return "strict-console"
		}
		prefix = "diagnostic:"
	}
	type snapshot struct {
		Media  struct{ Kind, Pixels string }
		Frames *struct {
			Visible, Populated int
			Incomplete         bool
			Blocked            []int
		}
		Elements int
		Text     string
		Controls []string
	}
	// A click may reveal a blocked frame that neither endpoint shows.
	blocked := v.Frames.Blocked
	if slices.ContainsFunc(blocked, func(n int) bool { return n <= 0 }) {
		return "failed"
	}
	visible := func(view snapshot) bool {
		frames := view.Frames
		if frames != nil {
			if frames.Incomplete || frames.Populated < 0 || frames.Visible != frames.Populated+len(frames.Blocked) {
				return false
			}
			for i, n := range frames.Blocked {
				if n <= 0 || slices.Contains(frames.Blocked[:i], n) {
					return false
				}
			}
			blocked = append(blocked, frames.Blocked...)
		}
		return view.Elements > 0 && (frames != nil && frames.Visible > 0 || strings.TrimSpace(view.Text) != "" || len(view.Controls) > 0 ||
			screenshot && (view.Media.Kind == "canvas" || view.Media.Kind == "video") && len(view.Media.Pixels) == 16)
	}
	result := func(outcome string) string {
		if len(blocked) > 0 {
			return prefix + "blocked:" + frameNumbers(blocked) + ":" + outcome
		}
		return prefix + outcome
	}
	var view snapshot
	if json.Unmarshal(v.Before, &view) != nil {
		return "failed"
	}
	if !visible(view) {
		if !screenshot && view.Media.Pixels != "" {
			return "needs-image"
		}
		return "failed"
	}
	if clicks == 0 {
		for _, control := range view.Controls {
			if !strings.HasSuffix(control, " disabled") && (strings.HasPrefix(control, "button ") || strings.HasPrefix(control, "summary ")) {
				return result("interactive")
			}
		}
		return result("viewed")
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
				return result("unchanged")
			}
		}
	} else if clicks != 1 || bytes.Equal(v.Before, v.After) {
		return result("unchanged")
	}
	if v.LinkOnly {
		return result("navigated")
	}
	return result("changed")
}

// The browser runs outside the original transaction. Recheck the assignment,
// turn and revision before saving a late result. Only an assigned reviewer
// can write proof. A team checking its own preview cannot satisfy the gate.
func (s *Service) savePreviewObservation(ctx context.Context, key previewAttempt, t target, req *linkv1.ReadDesignRecordRequest, report []byte, imagePresent bool, inputFiles []byte) (string, error) {
	var outcome string
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		// A candidate review returns the observation to the assigned agent.
		// The runner records its checked response against the frozen manifest.
		// Never promote a browser request to a pass on a team's submission.
		var assigned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_review_workers w
   JOIN import_candidate_reviews c ON c.project_id=w.project_id AND c.manifest=w.manifest
   JOIN agents a ON a.id=w.worker_id AND a.project_id=w.project_id
   WHERE w.worker_id=$1 AND w.project_id=$2 AND w.area IN ('interface','integration') AND w.answer IS NULL
   AND c.problem='' AND c.verdict='' AND a.role='reviewer' AND a.state='working' AND a.active_turn=$3
   AND (SELECT max(revision) FROM mockup_revisions WHERE scope=$4)=$5)`, key.agent, t.projectID, key.turn, t.key(), key.revision).Scan(&assigned); err != nil {
			return err
		}
		if assigned {
			if report != nil {
				outcome = previewOutcome(report, len(req.Clicks), "", imagePresent)
				if req.GetKind() == "preview_review" {
					outcome = sweepOutcome(report, imagePresent, outcome, req.GetCursor())
				}
			}
			return nil
		}
		var id, goal string
		var current bool
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT r.sprint_id FROM import_reviews r
 JOIN sprints sp ON sp.id=r.sprint_id JOIN agents a ON a.id=r.worker_id
 WHERE r.worker_id=$1 AND sp.project_id=$2 AND sp.phase_id='verify' AND a.active_turn=$3
 AND a.project_id=sp.project_id AND a.role='reviewer' AND a.state='working'),''),
 coalesce((SELECT max(revision) FROM mockup_revisions WHERE scope=$4)=$5,false)`, key.agent, t.projectID, key.turn, t.key(), key.revision).Scan(&id, &current); err != nil || id == "" {
			return err
		}
		if report == nil {
			if err := board.InvalidatePreviewPass(ctx, tx, id); err != nil {
				return err
			}
			if !current {
				return nil
			}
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
		styled := 0
		if hasStyleOptions(req) {
			styled = 1
			actions, _ = json.Marshal([]any{req.Clicks, req.ColorScheme, req.StyleSelector, req.StyleProperties, req.StyleAttributes})
		}
		ah, oh := sha256.Sum256(actions), sha256.Sum256(report)
		if req.GetKind() == "preview_review" {
			var piece sweepReport
			_ = json.Unmarshal(report, &piece)
			if piece.more() && imagePresent && len(piece.Errors) == 0 {
				ah = sha256.Sum256([]byte("sweep-piece/" + req.GetCursor()))
			} else {
				copy(ah[:], board.SweepAction())
			}
		}
		var prior []byte
		if err := tx.QueryRow(ctx, `SELECT sp.goal,o.input_files FROM sprints sp JOIN import_reviews r ON r.sprint_id=sp.id
 LEFT JOIN import_preview_observations o ON o.sprint_id=r.sprint_id AND o.submission=r.submission AND o.scope_sha256=r.scope_sha256
 AND o.revision=$3 AND o.target=$4 AND o.state_name=$5 AND o.viewport=$6 AND o.action_sha256=$7
 WHERE sp.id=$1 AND r.worker_id=$2`, id, key.agent, key.revision, target, req.GetState(), viewport, ah[:]).Scan(&goal, &prior); err != nil {
			return err
		}
		outcome = previewOutcome(report, len(req.Clicks), goal, imagePresent)
		if req.GetKind() == "preview_review" {
			outcome = sweepOutcome(report, imagePresent, outcome, req.GetCursor())
		}
		if current && (strings.HasSuffix(outcome, "viewed") || strings.HasSuffix(outcome, "interactive") || strings.HasSuffix(outcome, "navigated") || strings.HasSuffix(outcome, ":changed") || outcome == "changed") {
			if _, err := tx.Exec(ctx, "UPDATE import_reviews SET browser_blocked=0 WHERE worker_id=$1 AND sprint_id=$2 AND browser_blocked<>0", key.agent, id); err != nil {
				return err
			}
		}
		// A peer can register an unrelated screen before this call
		// returns. Save failures against the inspected revision, since
		// the board can still use its observations for an identical
		// assignment. Never promote a late success.
		if outcome == "failed" || outcome == "runtime-failure" || outcome == "strict-console" || outcome == "needs-image" || strings.HasSuffix(outcome, "unchanged") {
			if err := board.InvalidatePreviewPass(ctx, tx, id); err != nil {
				return err
			}
		} else if !current {
			outcome = ""
			return nil
		}
		if outcome != "viewed" && outcome != "interactive" && outcome != "changed" {
			inputFiles = nil
		}
		// Repeated actions can read different words from the same catalog.
		// Keep exact file matching when the trace varies. The upsert must
		// still see the same prior evidence we just compared.
		var common []byte
		if len(prior) > 0 && len(inputFiles) > 0 && !bytes.Equal(prior, inputFiles) {
			common = board.CommonPreviewInputs(prior, inputFiles)
		}
		_, err := tx.Exec(ctx, `INSERT INTO import_preview_observations
 (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,worker_id,observation_sha256,action_sha256,outcome,input_files,styled)
 SELECT sprint_id,submission,scope_sha256,$3,$4,$5,$6,worker_id,$7,$8,$9,$10,$11 FROM import_reviews WHERE worker_id=$1 AND sprint_id=$2
 ON CONFLICT (sprint_id,submission,scope_sha256,revision,target,state_name,viewport,action_sha256) DO UPDATE
 SET worker_id=excluded.worker_id,observation_sha256=excluded.observation_sha256,outcome=excluded.outcome,input_files=CASE
 WHEN import_preview_observations.input_files=excluded.input_files THEN excluded.input_files
 WHEN import_preview_observations.input_files=$12 THEN $13
 ELSE NULL END,styled=excluded.styled
 WHERE excluded.outcome IN ('strict-console','runtime-failure') OR import_preview_observations.outcome NOT IN ('strict-console','runtime-failure')`, key.agent, id, key.revision, target, req.GetState(), viewport, oh[:], ah[:], outcome, inputFiles, styled, prior, common)
		return err
	})
	return outcome, err
}
