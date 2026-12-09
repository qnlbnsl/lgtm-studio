package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

// ReviewContext derives author and additional-review identities from verified processes.
// A blocked author remains a refusal until a verified replacement reruns its task.
func (s *Service) ReviewContext(ctx context.Context, q Querier, req *md.Request, reviewTask string) error {
	if req.Key.Kind != md.Reviewer || req.ProjectID == "" || req.ReviewedSubjectID == "" {
		return ErrAssignment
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
	rows, err := q.Query(ctx, `SELECT a.agent_id,a.start_id,a.state,(t.id=$2 OR ($3 AND t.kind IN (1,2)))
 FROM model_policy_assignments a JOIN tasks t ON t.id=a.task_id
 WHERE t.project_id=$1 AND t.id<>$4 AND (
  ((t.id=$2 OR ($3 AND t.kind IN (1,2))) AND (a.state IN ('active','completed') OR
   (a.state='blocked' AND NOT EXISTS(SELECT FROM model_policy_assignments newer WHERE newer.task_id=a.task_id AND newer.state IN ('active','completed') AND (newer.created_at,newer.id)>(a.created_at,a.id))))) OR
  (t.kind=3 AND (t.subject_task_id=$2 OR ($3 AND t.whole_flow_review)) AND a.state IN ('active','completed'))
 ) ORDER BY a.agent_id,a.start_id LIMIT 257`, req.ProjectID, req.ReviewedSubjectID, req.WholeFlow, reviewTask)
	if err != nil {
		return err
	}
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
	req.AuthorVendors = nil
	req.AdditionalReviewerVendors = nil
	for _, e := range all {
		if e.state == "blocked" {
			return ErrAssignment
		}
		if err = s.VerifiedProcess(ctx, q, e.agent, e.start); err != nil {
			if !e.author && errors.Is(err, ErrAssignment) {
				continue
			} // An unverified reservation supplies no independent-review evidence.
			return err
		}
		vendor, err := s.observedVendor(ctx, q, e.agent, e.start)
		if err != nil {
			return err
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
	for _, m := range s.list.Models {
		if m.Canonical == canonical || slices.Contains(m.Aliases, canonical) {
			return m.Vendor, nil
		}
	}
	return "", ErrAssignment
}
