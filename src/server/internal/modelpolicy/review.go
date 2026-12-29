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
	rows, err := q.Query(ctx, `SELECT a.agent_id,a.start_id,CASE WHEN a.state='blocked' AND `+replacedAuthor+` THEN 'replaced' ELSE a.state END,(t.id=$2 OR ($3 AND t.kind IN (1,2)))
 FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
 WHERE t.project_id=$1 AND t.id<>$4 AND (
  ((t.id=$2 OR ($3 AND t.kind IN (1,2))) AND a.state IN ('active','completed','blocked')) OR
  (t.kind=3 AND (t.subject_task_id=$2 OR ($3 AND t.whole_flow_review)) AND a.state IN ('active','completed'))
 ) ORDER BY a.agent_id,a.start_id LIMIT 257`, req.ProjectID, req.ReviewedSubjectID, req.WholeFlow, reviewTask)
	if err != nil {
		return err
	}
	req.AuthorVendors = nil
	return s.collectReviewEvidence(ctx, q, req, rows)
}

// replacedAuthor holds for a blocked assignment whose task another assignment took over.
const replacedAuthor = `EXISTS(SELECT 1 FROM model_policy_assignments newer
 WHERE newer.task_id=a.task_id AND newer.state IN ('active','completed') AND (newer.created_at,newer.id)>(a.created_at,a.id))`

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
	rows, err := q.Query(ctx, `
SELECT a.agent_id, a.start_id, CASE WHEN a.state='blocked' AND `+replacedAuthor+` THEN 'replaced' ELSE a.state END, t.kind <> 3
FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
WHERE t.project_id=$1 AND (t.sprint_id=$2 OR $3) AND t.id<>$4 AND (
  (t.kind<>3 AND a.state IN ('active','completed','blocked')) OR
  (t.kind=3 AND t.series_id=(SELECT series_id FROM tasks WHERE id=$4)
    AND t.round=(SELECT round FROM tasks WHERE id=$4) AND a.state IN ('active','completed'))
) ORDER BY a.agent_id,a.start_id LIMIT 257`, req.ProjectID, sprint, req.WholeFlow, reviewTask)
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
}

func (e *UnverifiedAuthor) Error() string { return e.Sentence(e.AgentID) }
func (e *UnverifiedAuthor) Unwrap() error { return ErrAssignment }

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
			for _, o := range selection.GetObservations() {
				if vendor := s.modelVendor(o.GetSelection().GetCanonicalModel()); vendor != "" && !slices.Contains(req.AuthorVendors, vendor) {
					req.AuthorVendors = append(req.AuthorVendors, vendor)
				}
			}
			continue
		}
		if err = s.VerifiedProcess(ctx, q, e.agent, e.start); err != nil {
			if !e.author && errors.Is(err, ErrAssignment) {
				continue
			} // An unverified reservation supplies no independent-review evidence.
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
