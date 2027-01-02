package board

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The option of the coverage question that leaves the interface out of the import. See requests/import_choice.go.
const skipInterfaceOption = 3

// GetImportProgress counts what an import project has recorded and verified, from the records that the
// server already keeps. Selected interface cells use the captured states and their three checks.
func (s *Service) GetImportProgress(ctx context.Context, req *connect.Request[webv1.GetImportProgressRequest]) (*connect.Response[webv1.GetImportProgressResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, errSignIn
	}
	project := req.Msg.GetProjectId()
	if !validID(project) {
		return nil, errInvalidID
	}
	response := &webv1.GetImportProgressResponse{}
	err := s.board.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := importProgress(ctx, tx, project, response); err != nil {
			return err
		}
		if err := importReviewProgress(ctx, tx, project, response); err != nil {
			return err
		}
		if s.board.CompositionProgress != nil {
			if err := s.board.CompositionProgress(ctx, tx, project, response); err != nil {
				return err
			}
		}
		if s.board.DrawingProgress != nil {
			drawing, err := s.board.DrawingProgress(ctx, tx, project)
			if err != nil {
				return err
			}
			response.Drawing = drawing
		}
		return nil
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(response), nil
}

func importProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	extras, err := projects.ImportExtras(ctx, q, project)
	if err != nil {
		return err
	}
	return importProgressFor(ctx, q, project, extras, out, false)
}

// A finish or resume already holds the project and its saved choices. It is final: a check counts only for
// the registered drawing. The progress that a person sees counts every check that is valid now.
func importProgressFor(ctx context.Context, q querier, project string, extras *webv1.ImportExtras, out *webv1.GetImportProgressResponse, final bool) error {
	left, err := importLeftOut(ctx, q, project, extras)
	if err != nil {
		return err
	}
	out.LeftOut = left
	selected := slices.ContainsFunc(extras.GetCells(), func(c *webv1.ImportExtraChoice) bool {
		return c.Timing == webv1.ImportExtraChoice_TIMING_NOW && c.Part == webv1.ImportPart_IMPORT_PART_INTERFACE
	})
	// Skipping the environment defers every selected interface cell, including
	// drawings that a previous import already saved in the repository.
	selected = selected && !slices.ContainsFunc(left, func(x *webv1.ImportLeftOut) bool { return x.Kind == "interface" })
	if selected {
		file, _, digest, err := registeredUIDrawing(ctx, q, project)
		if err != nil {
			return err
		}
		if err := uiMeasures(ctx, q, project, extras, out, file, digest, final); err != nil {
			return err
		}
		assigned, err := drawingAssignments(ctx, q, project, out)
		if err != nil {
			return err
		}
		if err := builtInterface(ctx, q, project, extras, assigned, out); err != nil {
			return err
		}
	}
	return importTests(ctx, q, project, extras, out)
}

// Drawing states count once across teams. A guide or registration-only
// assignment still needs its own board row, even if its title names a screen.
func drawingAssignments(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) ([]assignedInterface, error) {
	rows, err := q.Query(ctx, `SELECT s.id,s.goal,
 coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),'')
 FROM sprints s WHERE s.project_id=$1 ORDER BY s.number`, project)
	if err != nil {
		return nil, err
	}
	type assignment struct{ ID, Goal, Inventory string }
	sprints, err := pgx.CollectRows(rows, pgx.RowToStructByPos[assignment])
	if err != nil {
		return nil, err
	}
	empty := true
	var assigned []assignedInterface
	for _, sp := range sprints {
		checks := acceptance.Checks("sprint/"+sp.ID, sp.Goal, "")
		selected, known := screenInventory(checks, sp.Inventory)
		_, standalone := acceptance.ComponentChecks(checks)
		if standalone && len(acceptance.InventoryComponents(sp.Inventory)) == 0 {
			out.Parts = append(out.Parts, pendingComponents(sp.ID))
			clearTotals(out.ComponentsRecorded, out.ComponentsVerified)
		}
		var components []string
		if standalone {
			components = acceptance.InventoryComponents(sp.Inventory)
		}
		if !selected {
			if len(components) > 0 {
				assigned = append(assigned, assignedInterface{sprint: sp.ID, components: components})
			}
			continue
		}
		if !known {
			out.Parts = append(out.Parts, pendingScreens(sp.ID, checks))
			clearTotals(out.ScreensRecorded, out.ScreensVerified)
			empty = false
			continue
		}
		ids, err := assignedScreens(ctx, q, project, sp.ID, sp.Inventory, checks)
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			empty = false
		}
		if len(ids) > 0 || len(components) > 0 {
			assigned = append(assigned, assignedInterface{sprint: sp.ID, screens: ids, components: components})
		} else if !standalone {
			out.EmptyScreenSprintIds = append(out.EmptyScreenSprintIds, sp.ID)
		}
	}
	if empty && len(out.EmptyScreenSprintIds) > 0 && out.ScreensRecorded.Total == 0 {
		out.ScreensRecorded.TotalKnown = true
		out.ScreensVerified.TotalKnown = true
	}
	return assigned, nil
}

// The drawing can already contain verified items from another assignment.
// Keep those counts, but wait for every inventory before reporting a total.
func clearTotals(measures ...*webv1.ImportMeasure) {
	for _, m := range measures {
		m.Total, m.TotalKnown = 0, false
	}
}

func pendingScreens(sprint string, checks []*acceptance.Check) *webv1.ImportProgressPart {
	return &webv1.ImportProgressPart{SprintId: sprint, Capability: webv1.ImportPart_IMPORT_PART_INTERFACE, AgreedScreens: screenTarget(checks),
		InventoryPending: true, ScreensRecorded: measure(0, 0, false), ScreensVerified: measure(0, 0, false)}
}

func pendingComponents(sprint string) *webv1.ImportProgressPart {
	return &webv1.ImportProgressPart{SprintId: sprint, Capability: webv1.ImportPart_IMPORT_PART_INTERFACE,
		InventoryPending: true, ComponentsRecorded: measure(0, 0, false), ComponentsVerified: measure(0, 0, false)}
}

// screenTarget returns the number of screens that a deliverable names. The text that Studio proposes says
// one screen until the lead replaces it, so one is no number yet. A named screen counts itself.
func screenTarget(checks []*acceptance.Check) uint32 {
	var total, named uint32
	for _, c := range checks {
		if n, err := strconv.ParseUint(acceptance.Tag(c, "screens"), 10, 16); err == nil {
			total += uint32(n)
		}
		if acceptance.Tag(c, "screen") != "" {
			named++
		}
	}
	if total == 1 {
		total = 0
	}
	return max(total, named)
}

func measure(count, total int, known bool) *webv1.ImportMeasure {
	m := &webv1.ImportMeasure{Count: uint32(count), TotalKnown: known}
	if known {
		m.Total = uint32(total)
	}
	return m
}

// A named target is useful even before inventory, but only an inventory answer
// closes the denominator. An explicit "none" is different from an absent line.
func screenInventory(checks []*acceptance.Check, text string) (selected, complete bool) {
	linked, standalone := acceptance.ComponentChecks(checks)
	for _, c := range checks {
		if acceptance.Tag(c, "screens") != "" || acceptance.Tag(c, "screen") != "" || linked {
			selected = true
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		if list, ok := strings.CutPrefix(strings.TrimSpace(line), "Screens:"); ok && strings.TrimSpace(list) != "" {
			if standalone && !selected && emptyScreenInventory.MatchString(strings.TrimSpace(list)) {
				continue
			}
			return true, true
		}
	}
	return selected, false
}

// Match repository paths on directory boundaries. A nested unchecked component
// still owns its files. Its parent must not receive credit for them.
func progressComponent(extras *webv1.ImportExtras, kind webv1.ImportPart, dir string) string {
	var owner string
	for _, cell := range extras.GetCells() {
		if cell.Part != kind {
			continue
		}
		key := cell.Component
		if (dir == key || strings.HasPrefix(dir, key+"/") || (key == "Root" && dir == ".")) && len(key) > len(owner) {
			owner = key
		}
	}
	return owner
}

// Only a mapped Now cell counts toward the selected interface.
func importInterfaceOwner(extras *webv1.ImportExtras, owner string) bool {
	if extras == nil {
		return true
	}
	if owner == "" {
		return false
	}
	return slices.ContainsFunc(extras.Cells, func(c *webv1.ImportExtraChoice) bool {
		return c.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && c.Component == owner && c.Timing == webv1.ImportExtraChoice_TIMING_NOW
	})
}

// importLeftOut reads what the owner's answers left out of the import: the products that the owner
// unchecked, test settings kept to discovery, and an interface that the owner skipped. It reads the
// durable request records, so it still answers after the request feed has dropped the closed requests.
func importLeftOut(ctx context.Context, q querier, project string, extras *webv1.ImportExtras) ([]*webv1.ImportLeftOut, error) {
	var left []*webv1.ImportLeftOut
	rows, err := q.Query(ctx, `SELECT c.kind,r.body,r.answer FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND c.kind IN ('products','coverage') AND NOT r.open AND r.outcome=$2 AND r.answer IS NOT NULL ORDER BY c.kind`,
		project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	if err != nil {
		return nil, err
	}
	type choice struct {
		kind         string
		body, answer []byte
	}
	choices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (choice, error) {
		var c choice
		return c, row.Scan(&c.kind, &c.body, &c.answer)
	})
	if err != nil {
		return nil, err
	}
	for _, c := range choices {
		var question linkv1.QuestionAsked
		var answer webv1.RequestAnswer
		if proto.Unmarshal(c.body, &question) != nil || proto.Unmarshal(c.answer, &answer) != nil || len(question.Questions) == 0 {
			continue
		}
		options := question.Questions[0].Options
		var picked []uint32
		if given := answer.GetAnswers().GetAnswers(); len(given) > 0 {
			picked = given[0].Options
		}
		switch c.kind {
		case "products":
			for i, option := range options {
				if !slices.Contains(picked, uint32(i)) {
					left = append(left, &webv1.ImportLeftOut{Kind: "product", Label: option.Label})
				}
			}
		case "coverage":
			if extras == nil && slices.Contains(picked, skipInterfaceOption) && len(options) > skipInterfaceOption {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: "interface", Answer: options[skipInterfaceOption].Label})
			}
		}
	}
	var testing, setup string
	err = q.QueryRow(ctx, "SELECT testing,setup_policy FROM import_options WHERE project_id=$1", project).Scan(&testing, &setup)
	if errors.Is(err, pgx.ErrNoRows) {
		return left, nil
	}
	if err != nil {
		return nil, err
	}
	// Finish supersedes the earlier coverage and testing answers. The durable
	// environment decision comes later and applies to every selected preview.
	if setup == "skip" {
		for _, cell := range extras.GetCells() {
			if cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: cell.Component, Answer: "Skip previews"})
			}
		}
	}
	if extras == nil && testing == "discover" {
		left = append(left, &webv1.ImportLeftOut{Kind: "tests", Label: "tests", Answer: "Discover only"})
	}
	return left, nil
}

// A reviewer belongs to a candidate assignment, independent of the team's sprint.
func importReviewProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	var phase, deliveryProblem, reviewProblem, lastWait, manifest string
	var completed []byte
	var status int32
	var ending bool
	// A candidate can be held before a verdict, even when every worker
	// answered. A wait for capacity alone does not block delivery.
	err := q.QueryRow(ctx, `SELECT p.import_status,p.import_end_requested,coalesce(ps.phase_id,''),
 coalesce(ps.delivery_problem,''),CASE WHEN c.verdict='' THEN c.problem ELSE '' END,
 coalesce(c.manifest,''),CASE WHEN c.verdict='' THEN c.last_wait ELSE '' END,
 CASE WHEN c.problem<>'' OR c.verdict<>'' OR EXISTS(SELECT 1 FROM import_finding_overrides o
       WHERE o.project_id=c.project_id AND o.manifest=c.manifest) THEN c.pending END
 FROM projects p LEFT JOIN project_stages ps ON ps.project_id=p.id
 LEFT JOIN import_candidate_reviews c ON c.project_id=p.id WHERE p.id=$1`, project).Scan(&status, &ending, &phase, &deliveryProblem, &reviewProblem, &manifest, &lastWait, &completed)
	if err != nil {
		return err
	}
	switch {
	case webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_COMPLETE:
		out.Delivery = "done"
	case ending || webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_PARTIAL || webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH:
		out.Delivery = "blocked"
	case deliveryProblem != "" || reviewProblem != "":
		out.Delivery = "blocked"
	case phase == "publishing" || phase == "handover":
		out.Delivery = "running"
	default:
		out.Delivery = "queued"
	}
	if out.Delivery != "done" {
		out.ReviewBlocked = reviewProblem != ""
		out.ReviewProblem = cmp.Or(reviewProblem, deliveryProblem, lastWait)
	}
	out.ReviewManifest = manifest
	if err := findingOverrides(ctx, q, project, out); err != nil {
		return err
	}
	if out.ReviewBlocked {
		if err := importRepairProgress(ctx, q, project, manifest, out); err != nil {
			return err
		}
	}
	// Only the runner interprets reviewer answers. A hold on the candidate
	// does not tell us which assignment reported a finding.
	summaries := make(map[string]*linkv1.ImportReviewSummary)
	progress := new(linkv1.ImportReviewProgress)
	if len(completed) > 0 {
		if err := proto.Unmarshal(completed, progress); err != nil {
			return err
		}
		if progress.Manifest == manifest {
			out.ReviewRetryable = out.ReviewRetryable || out.ReviewBlocked && len(progress.Assignments) > 0
			if out.ReviewBlocked && len(progress.Assignments) == 0 && lastWait != "" && lastWait != reviewProblem {
				out.ReviewProblem = lastWait + "\n\n" + reviewProblem
			}
			for _, summary := range progress.Summaries {
				// The server's unanswered placeholder expires as soon as
				// the hold clears. The replacement has the same assignment.
				if len(progress.Assignments) > 0 && reviewProblem == "" && summary.WorkerId == "" {
					continue
				}
				summaries[summary.AssignmentId] = summary
			}
		}
	}
	// The runner's assignments describe the complete candidate. A team
	// submission is never enough to show a positive verdict.
	candidate, err := q.Query(ctx, `SELECT w.assignment_id,w.area,w.worker_id,
 CASE WHEN c.verdict='' AND NOT w.retry_requested AND (w.stopped OR (w.answer IS NULL AND (a.owner_stopped_start=a.start_id OR a.cancel_requested_turn=a.last_turn))) THEN 'stopped'
      WHEN c.verdict='' AND w.stopped AND w.retry_requested THEN 'queued'
      WHEN w.answer='' THEN 'blocked'
      WHEN c.verdict<>'' THEN 'done'
      WHEN w.answer IS NOT NULL THEN 'answered'
      ELSE 'running' END
 FROM import_review_workers w JOIN import_candidate_reviews c ON c.project_id=w.project_id AND c.manifest=w.manifest
 LEFT JOIN agents a ON a.id=w.worker_id AND a.project_id=w.project_id
 WHERE w.project_id=$1 AND w.manifest=$2
 UNION ALL SELECT blocked_assignment,'Reviewer permission','','blocked' FROM import_candidate_reviews
 WHERE project_id=$1 AND manifest=$2 AND blocked_assignment<>'' AND verdict=''
 ORDER BY 2,1`, project, manifest)
	if err != nil {
		return err
	}
	defer candidate.Close()
	for candidate.Next() {
		a := &webv1.ImportReviewProgress{Number: uint32(len(out.Reviews) + 1)}
		if err := candidate.Scan(&a.AssignmentId, &a.Title, &a.ReviewerId, &a.State); err != nil {
			return err
		}
		if a.State == "stopped" {
			a.State = "blocked"
			if out.Delivery != "done" && (!out.ReviewBlocked || out.ReviewRetryable || lastWait == ImportReviewStoppedWait) {
				out.Delivery = "blocked"
				out.ReviewBlocked = true
				out.ReviewRetryable = true
				if !strings.Contains(out.ReviewProblem, ImportReviewStoppedWait) {
					out.ReviewProblem = strings.TrimSpace(ImportReviewStoppedWait + "\n\n" + out.ReviewProblem)
				}
			}
		}
		if summary := summaries[a.AssignmentId]; summary != nil && a.ReviewerId != "" {
			setReviewSummary(a, summary)
			delete(summaries, a.AssignmentId)
		}
		out.Reviews = append(out.Reviews, a)
	}
	if err := candidate.Err(); err != nil {
		return err
	}
	// The worker rows are scoped to the active batch. A previous independent
	// result can still belong to the candidate after a new batch starts.
	for _, summary := range progress.Summaries {
		if summaries[summary.AssignmentId] == nil || summary.WorkerId == "" {
			continue
		}
		a := &webv1.ImportReviewProgress{Number: uint32(len(out.Reviews) + 1), AssignmentId: summary.AssignmentId, Title: summary.Area, ReviewerId: summary.WorkerId}
		setReviewSummary(a, summary)
		out.Reviews = append(out.Reviews, a)
	}
	return nil
}

func setReviewSummary(a *webv1.ImportReviewProgress, summary *linkv1.ImportReviewSummary) {
	a.Findings, a.Fixes, a.Notes = summary.Findings, summary.Fixes, summary.Notes
	a.FindingIds, a.Overridden = summary.FindingIds, summary.Overridden
	if summary.Approved || summary.Overridden {
		a.State = "done"
	} else {
		a.State = "blocked"
	}
}

// A report belongs to one held candidate. It says nothing about whether the
// lead integrated the branch or the reviewers accepted the result.
func importRepairProgress(ctx context.Context, q querier, project, manifest string, out *webv1.GetImportProgressResponse) error {
	rows, err := q.Query(ctx, `SELECT assignment_id,area,worker_id,branch,
 CASE WHEN stopped OR (answer IS NULL AND worker_id IN (
 SELECT id FROM agents WHERE project_id=$1 AND (owner_stopped_start=start_id OR cancel_requested_turn=last_turn)
 )) THEN 'stopped' WHEN answer='' THEN 'blocked'
      WHEN answer IS NOT NULL THEN 'reported'
      WHEN worker_id='' THEN 'queued'
      ELSE 'running' END,
 CASE WHEN answer='' OR worker_id='' THEN problem ELSE coalesce(answer,'') END
 FROM import_repair_workers WHERE project_id=$1 AND manifest=$2 ORDER BY area,assignment_id`, project, manifest)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		a := new(webv1.ImportRepairProgress)
		if err := rows.Scan(&a.AssignmentId, &a.Area, &a.WorkerId, &a.Branch, &a.State, &a.Summary); err != nil {
			return err
		}
		if a.State == "stopped" {
			a.State = "blocked"
			a.Summary = "The owner stopped this repair. Only the owner can retry delivery to replace stopped builders."
			out.ReviewRetryable = true
		}
		out.Repairs = append(out.Repairs, a)
	}
	return rows.Err()
}
