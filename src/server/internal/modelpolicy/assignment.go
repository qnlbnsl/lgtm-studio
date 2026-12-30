package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func WorkRequest(role v1.AgentRole, workArea v1.ModelWorkArea, c linkv1.WorkerComplexity, required []v1.ModelCapability) (md.Request, error) {
	if len(required) > 6 {
		return md.Request{}, ErrAssignment
	}
	for i, cap := range required {
		if cap < v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE || cap > v1.ModelCapability_MODEL_CAPABILITY_REVIEWS || slices.Contains(required[:i], cap) {
			return md.Request{}, ErrAssignment
		}
	}
	kind := map[v1.AgentRole]md.Kind{v1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT: md.RepositoryAgent, v1.AgentRole_AGENT_ROLE_PROJECT_LEAD: md.ProjectLead, v1.AgentRole_AGENT_ROLE_TEAM_LEAD: md.TeamLead, v1.AgentRole_AGENT_ROLE_EXPLORER: md.Builder, v1.AgentRole_AGENT_ROLE_BUILDER: md.Builder, v1.AgentRole_AGENT_ROLE_TEST_WRITER: md.TestWriter, v1.AgentRole_AGENT_ROLE_REVIEWER: md.Reviewer}[role]
	key := md.Key{Kind: kind, Area: area(workArea), Complexity: md.Complexity(strings.ToLower(strings.TrimPrefix(c.String(), "WORKER_COMPLEXITY_")))}
	if key.Group() == md.Leads {
		key.Complexity = md.ComplexityNone
		if workArea == 0 {
			key.Area = md.None
		}
	}
	r := md.Request{Key: key, RunMode: "acp"}
	for _, c := range required {
		r.Required = append(r.Required, md.Capability(enumWord(c.String(), "MODEL_CAPABILITY_")))
	}
	if md.ValidateKey(key) != nil {
		return r, ErrAssignment
	}
	return r, nil
}

// ResumeTaskRequest rejects stale claims before a restart can bind a second
// author to submitted work. Dispatch checks the claim again before transport.
func (s *Service) ResumeTaskRequest(ctx context.Context, tx Querier, agent, task string) (ResolveRequest, error) {
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT state='blocked' FROM tasks
WHERE id=$1 AND state IN ('claimed','blocked') AND holder_agent_id=$2`, task, agent).Scan(&blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolveRequest{}, ErrAssignment
	}
	if err != nil {
		return ResolveRequest{}, err
	}
	r, err := s.TaskRequest(ctx, tx, task)
	r.ResumeBlocked = blocked
	return r, err
}

// TaskRequest derives classification and relationships from saved board data.
func (s *Service) TaskRequest(ctx context.Context, q Querier, task string) (ResolveRequest, error) {
	var role int32
	var c linkv1.WorkerComplexity
	var a v1.ModelWorkArea
	var caps []int32
	var reason string
	var readOnly bool
	var project, paired, subject string
	var revision uint64
	var files []string
	err := q.QueryRow(ctx, `SELECT project_id,kind,complexity,work_area,required_capabilities,complexity_reason,classification_revision,coalesce(tests_task_id,paired_build_task_id,''),coalesce(subject_task_id,''),files,read_only_boundary FROM tasks WHERE id=$1`, task).Scan(&project, &role, &c, &a, &caps, &reason, &revision, &paired, &subject, &files, &readOnly)
	if err != nil {
		return ResolveRequest{}, err
	}
	var required []v1.ModelCapability
	for _, c := range caps {
		required = append(required, v1.ModelCapability(c))
	}
	k := linkv1.TaskKind(role)
	r := v1.AgentRole_AGENT_ROLE_BUILDER
	if k == linkv1.TaskKind_TASK_KIND_TESTS {
		r = v1.AgentRole_AGENT_ROLE_TEST_WRITER
	}
	if k == linkv1.TaskKind_TASK_KIND_REVIEW {
		r = v1.AgentRole_AGENT_ROLE_REVIEWER
	}
	req, err := WorkRequest(r, a, c, required)
	if err != nil || strings.TrimSpace(reason) == "" {
		return ResolveRequest{}, ErrAssignment
	}
	req.ProjectID = project
	req.ReviewedSubjectID = subject
	if r == v1.AgentRole_AGENT_ROLE_BUILDER {
		req.PreferredBuilderVendor, err = s.importBuilderVendor(ctx, q, project, task)
		if err != nil {
			return ResolveRequest{}, err
		}
	}
	// A read-only boundary cannot contain writable files or production permissions.
	req.ReadOnly = readOnly && r == v1.AgentRole_AGENT_ROLE_BUILDER && len(files) == 0 && slices.Contains(required, v1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING) && !slices.Contains(required, v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE)
	if r == v1.AgentRole_AGENT_ROLE_TEST_WRITER {
		if paired == "" {
			_ = q.QueryRow(ctx, `SELECT id FROM tasks WHERE tests_task_id=$1 ORDER BY id LIMIT 1`, task).Scan(&paired)
		}
		if paired == "" {
			return ResolveRequest{}, ErrAssignment
		}

	}
	if r == v1.AgentRole_AGENT_ROLE_REVIEWER {
		var wholeFlow bool
		if err = q.QueryRow(ctx, "SELECT whole_flow_review FROM tasks WHERE id=$1", task).Scan(&wholeFlow); err != nil {
			return ResolveRequest{}, err
		}
		req.WholeFlow = wholeFlow
		if subject == "" {
			// Only the server can join a task to a round. Pin each review
			// exception and continuation to that exact round.
			if err = q.QueryRow(ctx, `SELECT 'round:' || series_id || ':' || round FROM tasks
WHERE id=$1 AND series_id IS NOT NULL AND round IS NOT NULL`, task).Scan(&subject); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ResolveRequest{}, ErrAssignment
				}
				return ResolveRequest{}, err
			}
			req.ReviewedSubjectID = subject
		}
		if err = s.ReviewContext(ctx, q, &req, task); err != nil {
			return ResolveRequest{}, err
		}
	}

	return ResolveRequest{Request: req, TaskID: task, ClassificationRevision: revision, PairedTaskID: paired, ReviewedSubjectID: subject, ComplexityReason: reason}, nil
}

// Assign resolves a new task from current preferences. A running process is never an extra rung.
func (s *Service) Assign(ctx context.Context, tx *store.Tx, agent, task string) (*v1.ModelResolution, error) {
	var out *v1.ModelResolution
	err := tx.Savepoint(ctx, func(child *store.Tx) error { var err error; out, err = s.assign(ctx, child, agent, task); return err })
	return out, err
}
func (s *Service) assign(ctx context.Context, tx *store.Tx, agent, task string) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	var data []byte
	var start, state string
	err := tx.QueryRow(ctx, `SELECT resolution,start_id,state FROM model_policy_assignments WHERE agent_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, agent).Scan(&data, &start, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAssignment
	}
	if err != nil {
		return nil, err
	}
	if state == "blocked" || state == "cancelled" {
		return nil, ErrAssignment
	}
	old := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, old); err != nil {
		return nil, err
	}
	r, err := s.TaskRequest(ctx, tx, task)
	if err != nil {
		return nil, err
	}
	granted := old.UserModelGrantId != "" || old.ReviewExceptionGrantId != ""
	// A handoff releases the task and needs a fresh assignment. A blocker
	// keeps the holder, including when the review could not wake its author.
	if old.TaskId == task && old.ClassificationRevision == r.ClassificationRevision {
		var starting bool
		var held string
		if err = tx.QueryRow(ctx, `SELECT state='starting' AND start_id=$2,
 coalesce((SELECT state FROM tasks WHERE id=$3 AND holder_agent_id=$1),'') FROM agents WHERE id=$1`, agent, start, task).Scan(&starting, &held); err != nil {
			return nil, err
		}
		correction := held == "blocked" && r.Request.Key.Kind == md.Builder && !granted
		switch {
		case state == "active" && starting:
			return old, nil
		case state == "completed" && correction:
			return old, s.ReturnForChanges(ctx, tx, agent, task)
		case state == "active" && (held == "claimed" || correction):
			binding, err := s.Binding(ctx, tx, agent)
			if err != nil {
				return nil, err
			}
			_, err = s.ValidateContinuation(ctx, tx, binding)
			return old, err
		}
	}
	if err = s.VerifiedProcess(ctx, tx, agent, start); err != nil {
		return nil, err
	}
	if granted {
		return nil, ErrAssignment
	}
	r.Request.TargetMachine = old.Placement.MachineId
	r.Request.RunMode = old.Placement.RunMode
	r.AssignmentID, err = store.NewID()
	if err != nil {
		return nil, err
	}
	r.LaunchID = r.AssignmentID
	resolved, err := s.ResolveInTx(ctx, tx, r)
	if err != nil {
		return nil, err
	}
	if resolved.Selection == nil || !SamePlacement(old.Placement, resolved.Placement) || old.Selection.ModelId != resolved.Selection.ModelId || old.Selection.CanonicalModel != resolved.Selection.CanonicalModel || old.Selection.Harness != resolved.Selection.Harness || old.Selection.EffortId != resolved.Selection.EffortId {
		return nil, ErrAssignment
	}
	if err = s.BindAssignment(ctx, tx, agent, start, resolved); err != nil {
		return nil, err
	}
	return resolved, nil
}

func (s *Service) CompleteAssignment(ctx context.Context, tx *store.Tx, agent, task string) error {
	if err := s.CheckCompletion(ctx, tx, agent, task); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1 AND task_id=$2 AND state='active'`, agent, task)
	return err
}

// ReturnForChanges restores the author's exact assignment after a review.
// A different assignment, launch, or classification cannot inherit its authority.
func (s *Service) ReturnForChanges(ctx context.Context, tx *store.Tx, agent, task string) error {
	return tx.Savepoint(ctx, func(child *store.Tx) error {
		if err := Lock(ctx, child); err != nil {
			return err
		}
		result, err := child.Exec(ctx, `
UPDATE model_policy_assignments SET state='active'
WHERE agent_id=$1 AND task_id=$2 AND state='completed'
  AND id=(SELECT id FROM model_policy_assignments WHERE agent_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1)
  AND EXISTS (SELECT FROM agents WHERE id=$1 AND (state IN ('working','idle')
    OR state='starting' AND idle_release='waking' AND start_id=model_policy_assignments.start_id))`, agent, task)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return ErrAssignment
		}
		binding, err := s.Binding(ctx, child, agent)
		if err != nil {
			return err
		}
		// A wake can retain the claim while its process is still unverified.
		// The review post waits for the new observation before delivery.
		var previous string
		err = child.QueryRow(ctx, `SELECT idle_previous_start FROM agents
 WHERE id=$1 AND start_id=$2 AND state='starting' AND idle_release='waking'`, agent, binding.ActiveLaunchId).Scan(&previous)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.ValidateContinuation(ctx, child, binding)
			return err
		}
		if err != nil {
			return err
		}
		r, _, err := s.newestAssignment(ctx, child, agent, binding.ActiveLaunchId)
		if err != nil {
			return err
		}
		if err = s.VerifiedProcess(ctx, child, agent, previous); err != nil {
			return err
		}
		if err = s.checkAssignmentPair(ctx, child, r); err != nil {
			return err
		}
		return s.checkProcessBinding(ctx, child, agent, binding.ActiveLaunchId, r)
	})
}

func (s *Service) InvalidateTask(ctx context.Context, tx *store.Tx, task string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE model_policy_assignments SET state='blocked',blocking_reason='The task classification changed. Resolve the assignment again.' WHERE task_id=$1 AND state IN ('active','completed')`, task)
	return err
}

func (s *Service) OriginalRequest(ctx context.Context, q Querier, id string) (ResolveRequest, error) {
	var data []byte
	var r ResolveRequest
	if err := q.QueryRow(ctx, `SELECT request FROM model_policy_resolutions WHERE id=$1`, id).Scan(&data); err != nil {
		return r, err
	}
	err := json.Unmarshal(data, &r)
	return r, err
}
