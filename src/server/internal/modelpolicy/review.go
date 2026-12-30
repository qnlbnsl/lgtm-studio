package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

// ReviewContext derives author and additional-review identities from verified processes.
// A blocked author remains a refusal until a verified replacement reruns its task.
func (s *Service) ReviewContext(ctx context.Context, q Querier, req *md.Request, reviewTask string) error {
	if req.Key.Kind != md.Reviewer || req.ProjectID == "" || req.ReviewedSubjectID == "" {
		return ErrAssignment
	}
	if strings.HasPrefix(req.ReviewedSubjectID, "round:") {
		return s.roundReviewContext(ctx, q, req, reviewTask)
	}
	// An ad hoc subject is identified by its immutable assignment, never by free text.
	var adHocAgent, adHocStart, adHocState string
	var adHocRequest []byte
	err := q.QueryRow(ctx, `SELECT agent_id,start_id,state,request FROM model_policy_assignments WHERE id=$1 AND task_id=''`, req.ReviewedSubjectID).Scan(&adHocAgent, &adHocStart, &adHocState, &adHocRequest)
	if err == nil {
		var saved ResolveRequest
		if err = json.Unmarshal(adHocRequest, &saved); err != nil {
			return err
		}
		if saved.Request.ProjectID != req.ProjectID || adHocState != "active" && adHocState != "completed" {
			return ErrAssignment
		}
		vendor, err := s.observedVendor(ctx, q, adHocAgent, adHocStart)
		if err != nil {
			return err
		}
		req.AuthorVendors, req.AdditionalReviewerVendors = []string{vendor}, nil
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	filter, err := importContributors(ctx, q, req.ProjectID)
	if err != nil {
		return err
	}
	rows, err := q.Query(ctx, `WITH contributors AS (
 SELECT a.id,a.task_id,a.created_at,a.agent_id,a.start_id,a.state,(t.id=$2 OR ($3 AND t.kind IN (1,2))) AS author
 FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
 WHERE t.project_id=$1 AND t.id<>$4 `+filter+` AND (
  ((t.id=$2 OR ($3 AND t.kind IN (1,2))) AND a.state IN ('active','completed','blocked')) OR
  (t.kind=3 AND (t.subject_task_id=$2 OR ($3 AND t.whole_flow_review)) AND a.state IN ('active','completed'))
 )) `+reviewEvidence, req.ProjectID, req.ReviewedSubjectID, req.WholeFlow, reviewTask)
	if err != nil {
		return err
	}
	req.AuthorVendors = nil
	return s.collectReviewEvidence(ctx, q, req, rows)
}

// Only work that can reach the task contributes to an import build: a submission or a commit that the
// runner verified, a shared checkout, or a branch that another agent went on with. Every earlier
// process of a contributor worked in the same checkout, so it counts as well, also on another model.
// If the board trimmed that part of the history, retain the possible author.
func importContributors(ctx context.Context, q Querier, project string) (string, error) {
	var importing bool
	if err := q.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id=$1", project).Scan(&importing); err != nil || !importing {
		return "", err
	}
	return ` AND (t.kind NOT IN (1,4) OR EXISTS (
 SELECT FROM task_events e WHERE e.task_id=a.task_id AND e.agent_id=a.agent_id
 AND e.kind=5 AND (e.outcome=1 OR e.commit IS NOT NULL) AND e.at>=a.created_at
 ) OR EXISTS (
 SELECT FROM agents w WHERE w.id=a.agent_id AND (w.branch IS NULL OR EXISTS (
  SELECT FROM agents n WHERE n.id<>w.id AND n.project_id=w.project_id AND n.branch=w.branch))
 ) OR (SELECT min(number)>1 AND min(at)>=a.created_at FROM task_events WHERE task_id=a.task_id))`, nil
}

func (s *Service) importBuilderVendor(ctx context.Context, q Querier, project, task string) (string, error) {
	filter, err := importContributors(ctx, q, project)
	if err != nil || filter == "" {
		return "", err
	}
	var agent, start string
	err = q.QueryRow(ctx, `SELECT a.agent_id,a.start_id FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
 WHERE t.project_id=$1 AND t.id=$2 AND a.state<>'cancelled' `+filter+`
 ORDER BY a.created_at DESC,a.id DESC LIMIT 1`, project, task).Scan(&agent, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	selection, err := s.Selection(ctx, q, agent, start)
	if err != nil || len(selection.GetObservations()) == 0 {
		return "", err
	}
	return s.modelVendor(selection.Observations[len(selection.Observations)-1].GetSelection().GetCanonicalModel()), nil
}

// Only a later contributor can replace a blocked author, or an earlier process of the same agent. The
// replacement must pass the same process checks as every other contributor.
const reviewEvidence = `SELECT a.agent_id,a.start_id,
 CASE WHEN EXISTS (
   SELECT 1 FROM contributors newer WHERE newer.task_id=a.task_id AND (a.state='blocked' OR newer.agent_id=a.agent_id AND newer.start_id<>a.start_id)
   AND newer.state IN ('active','completed') AND (newer.created_at,newer.id)>(a.created_at,a.id)
 ) THEN 'replaced' ELSE a.state END, a.author
 FROM contributors a ORDER BY a.agent_id,a.start_id LIMIT 257`

// A round is a review of the sprint, not a verdict on a single task.
// Recheck the opening lead and the sprint's contributors on each dispatch
// and continuation. Never trust a subject or vendor supplied by a worker.
func (s *Service) roundReviewContext(ctx context.Context, q Querier, req *md.Request, reviewTask string) error {
	var sprint, lead, start string
	err := q.QueryRow(ctx, `
SELECT t.sprint_id, a.agent_id, a.start_id
FROM tasks t JOIN review_series s ON s.id=t.series_id AND s.sprint_id=t.sprint_id AND s.project_id=t.project_id
JOIN review_rounds r ON r.series_id=s.id AND r.number=t.round
JOIN model_policy_assignments a ON a.id=r.author_assignment_id
JOIN agents author ON author.id=a.agent_id AND author.project_id=t.project_id
WHERE t.id=$1 AND t.project_id=$2 AND t.kind=3 AND t.subject_task_id IS NULL
  AND 'round:' || s.id || ':' || r.number = $3 AND r.closed_at IS NULL
  AND a.state IN ('active','completed')`, reviewTask, req.ProjectID, req.ReviewedSubjectID).Scan(&sprint, &lead, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssignment
	}
	if err != nil {
		return err
	}
	vendor, err := s.observedVendor(ctx, q, lead, start)
	if err != nil {
		return err
	}
	filter, err := importContributors(ctx, q, req.ProjectID)
	if err != nil {
		return err
	}
	rows, err := q.Query(ctx, `WITH contributors AS (
SELECT a.id,a.task_id,a.created_at,a.agent_id,a.start_id,a.state,t.kind <> 3 AS author
FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
WHERE t.project_id=$1 AND (t.sprint_id=$2 OR $3) AND t.id<>$4 `+filter+` AND (
  (t.kind<>3 AND a.state IN ('active','completed','blocked')) OR
  (t.kind=3 AND t.series_id=(SELECT series_id FROM tasks WHERE id=$4)
    AND t.round=(SELECT round FROM tasks WHERE id=$4) AND a.state IN ('active','completed'))
)) `+reviewEvidence, req.ProjectID, sprint, req.WholeFlow, reviewTask)
	if err != nil {
		return err
	}
	req.AuthorVendors = []string{vendor}
	return s.collectReviewEvidence(ctx, q, req, rows)
}

// UnverifiedAuthor is an ErrAssignment that names the agent whose assignment refuses a review.
type UnverifiedAuthor struct {
	AgentID string
	Blocked bool
	// Pending means that the agent runs and has not reported its model yet.
	Pending bool
}

func (e *UnverifiedAuthor) Error() string { return e.Sentence(e.AgentID) }
func (e *UnverifiedAuthor) Unwrap() error {
	if e.Pending {
		return ErrPlacementPending
	}
	return ErrAssignment
}

// Sentinel lets the store pass the refusal on as ErrAssignment.
func (e *UnverifiedAuthor) Sentinel() error { return ErrAssignment }

// Sentence states the cause with the caller's name of the agent.
func (e *UnverifiedAuthor) Sentence(name string) string {
	if e.Blocked {
		return "The review cannot start, because the assignment of agent " + name + " to the reviewed work is blocked."
	}
	return "The review cannot start, because Studio could not verify the model of agent " + name + ", which has an assignment to the reviewed work."
}

func unverifiedAuthor(agent string, err error) error {
	if errors.Is(err, ErrAssignment) {
		return &UnverifiedAuthor{AgentID: agent}
	}
	return err
}

func (s *Service) collectReviewEvidence(ctx context.Context, q Querier, req *md.Request, rows pgx.Rows) error {
	type evidence struct {
		agent, start, state string
		author              bool
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (evidence, error) {
		var e evidence
		err := row.Scan(&e.agent, &e.start, &e.state, &e.author)
		return e, err
	})
	if err != nil {
		return err
	}
	if len(all) > 256 {
		return ErrAssignment
	}
	req.AdditionalReviewerVendors = nil
	for _, e := range all {
		if e.state == "blocked" {
			return &UnverifiedAuthor{AgentID: e.agent, Blocked: true}
		}
		if e.state == "replaced" {
			// The replacement can continue from this author's last commit, so every vendor that the
			// author ran on counts. The replacement supplies the verified evidence.
			selection, err := s.Selection(ctx, q, e.agent, e.start)
			if err != nil {
				return err
			}
			// A process that never reported its model can only have run the requested one.
			models := []string{selection.GetRequested().GetSelection().GetCanonicalModel()}
			if len(selection.GetObservations()) > 0 {
				models = nil
				for _, o := range selection.Observations {
					models = append(models, o.GetSelection().GetCanonicalModel())
				}
			}
			for _, model := range models {
				vendor := s.modelVendor(model)
				if vendor == "" {
					return &UnverifiedAuthor{AgentID: e.agent}
				}
				if !slices.Contains(req.AuthorVendors, vendor) {
					req.AuthorVendors = append(req.AuthorVendors, vendor)
				}
			}
			continue
		}
		if err = s.verifiedProcess(ctx, q, e.agent, e.start); err != nil {
			pending := err == errVerificationPending
			if pending {
				err = ErrAssignment
			}
			if !e.author && errors.Is(err, ErrAssignment) {
				continue
			} // An unverified reservation supplies no independent-review evidence.
			if pending {
				// An author that wakes at the same time reports its model in a moment. One that ended does not.
				if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents WHERE id=$1 AND state NOT IN ('failed','stopped'))`, e.agent).Scan(&pending); err != nil {
					return err
				}
				return &UnverifiedAuthor{AgentID: e.agent, Pending: pending}
			}
			return unverifiedAuthor(e.agent, err)
		}
		vendor, err := s.observedVendor(ctx, q, e.agent, e.start)
		if err != nil {
			return unverifiedAuthor(e.agent, err)
		}
		target := &req.AuthorVendors
		if !e.author {
			target = &req.AdditionalReviewerVendors
		}
		if !slices.Contains(*target, vendor) {
			*target = append(*target, vendor)
		}
	}
	if len(req.AuthorVendors) == 0 {
		return ErrAssignment
	}
	slices.Sort(req.AuthorVendors)
	slices.Sort(req.AdditionalReviewerVendors)
	return nil
}

func (s *Service) observedVendor(ctx context.Context, q Querier, agent, start string) (string, error) {
	if err := s.VerifiedProcess(ctx, q, agent, start); err != nil {
		return "", err
	}
	observed, err := s.Selection(ctx, q, agent, start)
	if err != nil {
		return "", err
	}
	canonical := observed.Observations[len(observed.Observations)-1].GetSelection().GetCanonicalModel()
	if vendor := s.modelVendor(canonical); vendor != "" {
		return vendor, nil
	}
	return "", ErrAssignment
}

// modelVendor returns the vendor of a model of the catalog, or nothing.
func (s *Service) modelVendor(canonical string) string {
	for _, m := range s.catalog().Models {
		if m.Canonical == canonical || slices.Contains(m.Aliases, canonical) {
			return m.Vendor
		}
	}
	return ""
}
