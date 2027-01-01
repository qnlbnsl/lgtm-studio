package agents

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// Chats and crash recovery of a saved session need the assignment of the
// exact start. A cancelled quota attempt still identifies that conversation.
func (s *Service) resumeSelection(ctx context.Context, tx *store.Tx, agent, start string, exactStart bool) (*v1.AgentModelSelection, error) {
	if !exactStart {
		// A refused dispatch leaves a newer attempt in history. Its
		// selection never became the assignment of the saved session.
		return s.modelPolicy.Selection(ctx, tx, agent, start)
	}
	// An empty start asks for the latest selection, which may belong to an
	// earlier process. It cannot establish this session's identity.
	if start == "" {
		return nil, errResumeSessionChanged
	}
	previous, err := s.modelPolicy.Selection(ctx, tx, agent, start)
	if err != nil {
		return nil, err
	}
	r := previous.GetRequested()
	if r.GetSelection() == nil || r.GetPlacement() == nil {
		return nil, errResumeSessionChanged
	}
	var bound bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS (
        SELECT 1 FROM model_policy_assignments
        WHERE id=$1 AND agent_id=$2 AND start_id=$3 AND resolution_id=$4
    )`, r.AssignmentId, agent, start, r.Id).Scan(&bound); err != nil {
		return nil, err
	}
	if !bound {
		return nil, errResumeSessionChanged
	}
	return previous, nil
}

// savedLeadRequest reads the request that a project's lead was created with, or nil without one.
func savedLeadRequest(ctx context.Context, tx *store.Tx, agent string) (*v1.AgentModelSelection, error) {
	var data []byte
	if err := tx.QueryRow(ctx, "SELECT model_selection FROM agents WHERE id=$1", agent).Scan(&data); err != nil || len(data) == 0 {
		return nil, err
	}
	saved := &v1.AgentModelSelection{}
	if err := proto.Unmarshal(data, saved); err != nil || saved.GetRequested().GetId() == "" {
		return nil, err
	}
	return saved, nil
}

// resumeRequest reads the saved request of an agent as its next start asks it, without an account. A request
// that is absent is the one of the agent's role.
func (s *Service) resumeRequest(ctx context.Context, q machines.Querier, machine, agent string, mode v1.RunMode, selection *v1.AgentModelSelection, first bool) (modelpolicy.ResolveRequest, error) {
	var err error
	var r modelpolicy.ResolveRequest
	if selection != nil {
		r, err = s.modelPolicy.OriginalRequest(ctx, q, selection.Requested.Id)
		if err != nil {
			return r, err
		}
		// The selection identifies the process. Its first task may have finished before the lead
		// assigned another to the same start, so the last assignment of the start names the task. Its
		// state does not decide: a refused start or a changed classification ends an assignment, and the
		// builder still holds the task. ResumeTaskRequest checks that.
		if !first && selection.Requested.Selection != nil {
			var task, state string
			err = q.QueryRow(ctx, `SELECT last.task_id, last.state FROM agents a
JOIN model_policy_assignments last ON last.agent_id=a.id AND last.start_id=coalesce(a.idle_previous_start,a.start_id)
JOIN model_policy_assignments original ON original.agent_id=a.id AND original.start_id=last.start_id
WHERE a.id=$1 AND original.id=$2 AND original.resolution_id=$3
ORDER BY last.created_at DESC, last.id DESC LIMIT 1`,
				agent, selection.Requested.AssignmentId, selection.Requested.Id).Scan(&task, &state)
			if errors.Is(err, pgx.ErrNoRows) && r.TaskID != "" {
				return r, modelpolicy.ErrAssignment
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return r, err
			}
			// A paused, idle writer can still have an owner question after filing
			// its result. Resume the session without a task or a new turn. The
			// agent receives no authority over a released or transferred task.
			if err == nil && state == "completed" && task != "" {
				var idle bool
				if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a JOIN tasks t ON t.id=$2
 WHERE a.id=$1 AND a.failure_reason='paused' AND a.resume_mark='without_turn' AND a.session_id IS NOT NULL
 AND t.state IN ('done','dropped') AND t.holder_agent_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM tasks held WHERE held.holder_agent_id=a.id))`, agent, task).Scan(&idle); err != nil {
					return r, err
				}
				if idle {
					r = modelpolicy.ResolveRequest{Request: r.Request, OwnerSignIn: r.OwnerSignIn}
				}
			}
			// An agent that started without a task goes back to that after its task is finished.
			if err == nil && (r.TaskID != "" || state != "completed") {
				r.TaskID = task
			}
		}
		if r.TaskID != "" {
			r, err = s.modelPolicy.ResumeTaskRequest(ctx, q, agent, r.TaskID)
			if err != nil {
				return r, err
			}
		}
	} else {
		var role string
		var repository bool
		if err = q.QueryRow(ctx, `SELECT a.role,coalesce(p.kind='repository',false) FROM agents a JOIN projects p ON p.id=a.project_id WHERE a.id=$1`, agent).Scan(&role, &repository); err != nil {
			return r, err
		}
		kind := agentRoles[role]
		if role == "lead" && repository {
			kind = v1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
		}
		if role != "lead" && role != roleTeamLead {
			return r, modelpolicy.ErrAssignment
		}
		r.Request, err = modelpolicy.WorkRequest(kind, v1.ModelWorkArea_MODEL_WORK_AREA_NONE, 0, nil)
		if err != nil {
			return r, err
		}
	}
	// A replacement process requires current defaults or a new grant. Consumed authority never transfers.
	r.Request.ExactChoice = nil
	r.Request.GrantID = ""
	r.Request.ReviewException = nil
	r.Request.TargetMachine = machine
	r.Request.TargetSignIn = ""
	if !first && !r.Request.ImportPlanning {
		r.Request.TargetHarness = ""
	}
	if selection == nil || selection.Requested.Selection != nil {
		r.Request.UseConfiguredRunModes = false
		r.Request.RunMode = "acp"
		if mode == modeInteractive {
			r.Request.RunMode = "interactive"
		}
	}
	return r, nil
}

// resolveResumeModels resolves the saved request of an agent again. For a first start, the caller
// explains an order without a model itself, and gets the resolution without a selection.
func (s *Service) resolveResumeModels(ctx context.Context, tx *store.Tx, machine, agent, project string, mode v1.RunMode, targetSignIn string, selection *v1.AgentModelSelection, first bool) (*v1.ModelResolution, error) {
	if err := modelpolicy.CheckRunner(ctx, tx, machine, false); err != nil {
		return nil, err
	}
	if err := modelpolicy.Lock(ctx, tx); err != nil {
		return nil, err
	}
	r, err := s.resumeRequest(ctx, tx, machine, agent, mode, selection, first)
	if err != nil {
		return nil, err
	}
	saved := targetSignIn != ""
	r.Request.ProjectID = project
	// The owner's pick holds for every start. Without one, another account can take over, and after the
	// first start another harness.
	if !saved {
		if targetSignIn, err = s.pickedSignIn(ctx, tx, r.OwnerSignIn); err != nil {
			return nil, err
		}
	}
	r.Request.TargetSignIn = targetSignIn
	r.LaunchID, err = store.NewID()
	if err != nil {
		return nil, err
	}
	r.AttemptID = ""
	r.AssignmentID = r.LaunchID
	out, err := s.modelPolicy.ResolveInTx(ctx, tx, r)
	if err != nil {
		return nil, err
	}
	if out.Selection == nil {
		if first {
			return out, nil
		}
		account := selection.GetRequested().GetPlacement().GetSignInId()
		cause := resumeModelRefusal(out, machine, account)
		if saved && cause == modelpolicy.ErrAssignment {
			// Pinning the saved account can exclude the only available
			// placement. Keep the same refusal as a changed placement.
			cause = errResumeSessionChanged
			if accountUsedUp(out, machine, targetSignIn) {
				cause = errResumeUsedUp
			}
		}
		return nil, s.modelPolicy.RefusedStart(ctx, tx, out, cause)
	}
	return out, nil
}

// A saved ladder can supply the only evidence that the original account is
// signed out. The last ladder may have filtered out its suggestions already.
func resumeModelRefusal(out *v1.ModelResolution, machine, account string) error {
	signedOut := func(r *v1.ModelRungRejection) bool {
		return account != "" && r.MachineId == machine && r.SignInId == account &&
			r.Code == v1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN
	}
	if slices.ContainsFunc(out.Rejections, signedOut) || slices.ContainsFunc(out.UnavailableShippedSuggestions, signedOut) {
		return errResumeSignedOut
	}
	for _, scope := range out.ScopeFallbacks {
		if slices.ContainsFunc(scope.Rejections, signedOut) {
			return errResumeSignedOut
		}
	}
	return modelpolicy.ErrAssignment
}

// accountUsedUp reports whether the usage limit of this account refused a model that the agent may use.
func accountUsedUp(out *v1.ModelResolution, machine, account string) bool {
	return slices.ContainsFunc(slices.Concat(out.Rejections, out.UnavailableShippedSuggestions), func(r *v1.ModelRungRejection) bool {
		const used = v1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED
		return r.MachineId == machine && r.SignInId == account && (r.Code == used || slices.Contains(r.AdditionalCodes, used))
	})
}

func resolvedSignIn(r *v1.ModelResolution) *SignInChoice {
	if r == nil || strings.HasPrefix(r.Placement.SignInId, "local:") {
		return nil
	}
	return &SignInChoice{ID: r.Placement.SignInId, Revision: int64(r.Placement.CredentialRevision)}
}

type waitingRetirement struct {
	answers, otherMessages bool
	// Only direct owner messages and answers of this start can follow it into the next one.
	// Even an owner-authored post needs its original wake binding.
	keepOwnerStart string
	// An answer belongs to its conversation, so a new one does not take it.
	newSession bool
}

func (s *Service) retireWaitingMessages(ctx context.Context, tx *store.Tx, agent string, retire waitingRetirement) error {
	rows, err := tx.Query(ctx, `
SELECT w.item, w.start_id FROM agent_waiting_messages w
JOIN thread_items t ON t.agent_id = w.agent_id AND t.number = w.item
WHERE w.agent_id = $1 AND CASE
    WHEN $4 <> '' AND w.start_id = $4 AND t.start_id = $4
        AND t.kind = 'user' AND `+ownersOwnMessage+`
        AND (t.answered_request_id IS NULL OR NOT $5) THEN false
    WHEN t.answered_request_id IS NOT NULL THEN $2
    ELSE $3
END
ORDER BY w.item`, agent, retire.answers, retire.otherMessages, retire.keepOwnerStart, retire.newSession)
	if err != nil {
		return err
	}
	type waiting struct {
		item  int64
		start string
	}
	pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (waiting, error) {
		var w waiting
		err := row.Scan(&w.item, &w.start)
		return w, err
	})
	if err != nil {
		return err
	}
	for _, w := range pending {
		if err = s.refuseQueuedWake(ctx, tx, agent, w.item); err != nil {
			return err
		}
		if _, _, err = giveUpMessage(ctx, tx, agent, w.start, w.item, false, undeliveredReplaced); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) refuseQueuedWake(ctx context.Context, tx *store.Tx, agent string, item int64) error {
	var post *string
	if err := tx.QueryRow(ctx, `SELECT post_id FROM thread_items WHERE agent_id=$1 AND number=$2`, agent, item).Scan(&post); err != nil {
		return err
	}
	if post == nil {
		return nil
	}
	_, err := s.modelPolicy.ValidateWake(ctx, tx, *post, agent)
	return err
}
