package mockups

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Frame numbers are one-based positions in the document. Keep addresses and
// page-supplied labels out of the import results.
func frameNumbers(numbers []int) string {
	numbers = slices.Clone(numbers)
	slices.Sort(numbers)
	var parts []string
	for _, n := range slices.Compact(numbers) {
		parts = append(parts, strconv.Itoa(n))
	}
	return strings.Join(parts, ",")
}

// Classify the isolated browser report for the reviewer.
func previewOutcome(report []byte, clicks int, screenshot bool) string {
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
	// Keep console diagnostics visible alongside the interaction result.
	prefix := ""
	if v.ConsoleError {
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
// turn and revision before returning a result to a candidate reviewer.
func (s *Service) candidateObservation(ctx context.Context, key previewAttempt, t target, req *linkv1.ReadDesignRecordRequest, entry string, report []byte, imagePresent bool) (string, error) {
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
		if assigned && report != nil {
			outcome = previewOutcome(report, len(req.Clicks), imagePresent)
			if req.GetKind() == "preview_review" {
				outcome = sweepOutcome(report, imagePresent, outcome, req.GetCursor())
			}
			// Tie the browser observation to the authenticated worker and
			// saved revision. The runner checks coverage at verdict time.
			// A diagnostic is part of the report the reviewer must judge.
			// Preserve it in the reply while recording the actual observation.
			action := strings.TrimPrefix(outcome, "diagnostic:")
			if frames, ok := strings.CutPrefix(action, "blocked:"); ok {
				_, action, _ = strings.Cut(frames, ":")
			}
			if imagePresent && (action == "viewed" || action == "interactive" || action == "changed" || action == "navigated") {
				_, err := tx.Exec(ctx, "INSERT INTO import_review_previews(worker_id,revision,entry) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", key.agent, key.revision, entry)
				return err
			}
		}
		return nil
	})
	return outcome, err
}
