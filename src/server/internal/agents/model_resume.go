package agents

import (
	"context"
	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"strings"
)

func (s *Service) resolveResumeModels(ctx context.Context, tx *store.Tx, machine, agent, project string, mode v1.RunMode) (*v1.ModelResolution, error) {
	if err := modelpolicy.CheckClient(ctx, tx, machine, false); err != nil {
		return nil, err
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agent, "")
	if err != nil {
		return nil, err
	}
	var r modelpolicy.ResolveRequest
	if selection != nil {
		r, err = s.modelPolicy.OriginalRequest(ctx, tx, selection.Requested.Id)
		if err != nil {
			return nil, err
		}
		if r.TaskID != "" {
			r, err = s.modelPolicy.TaskRequest(ctx, tx, r.TaskID)
			if err != nil {
				return nil, err
			}
		}
	} else {
		var role string
		var repository bool
		if err = tx.QueryRow(ctx, `SELECT a.role,coalesce(p.kind='repository',false) FROM agents a JOIN projects p ON p.id=a.project_id WHERE a.id=$1`, agent).Scan(&role, &repository); err != nil {
			return nil, err
		}
		kind := agentRoles[role]
		if role == "lead" && repository {
			kind = v1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
		}
		if role != "lead" && role != roleTeamLead {
			return nil, modelpolicy.ErrAssignment
		}
		r.Request, err = modelpolicy.WorkRequest(kind, v1.ModelWorkArea_MODEL_WORK_AREA_NONE, 0, nil)
		if err != nil {
			return nil, err
		}
	}
	// A replacement process requires current defaults or a new grant. Consumed authority never transfers.
	r.Request.ExactChoice = nil
	r.Request.GrantID = ""
	r.Request.ReviewException = nil
	r.Request.ProjectID = project
	r.Request.TargetMachine = machine
	r.Request.TargetSignIn = ""
	r.Request.RunMode = "acp"
	if mode == modeInteractive {
		r.Request.RunMode = "interactive"
	}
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
		return nil, modelpolicy.ErrAssignment
	}
	return out, nil
}
func resolvedSignIn(r *v1.ModelResolution) *SignInChoice {
	if r == nil || strings.HasPrefix(r.Placement.SignInId, "local:") {
		return nil
	}
	return &SignInChoice{ID: r.Placement.SignInId, Revision: int64(r.Placement.CredentialRevision)}
}

func (s *Service) retireGovernedWaiting(ctx context.Context, tx *store.Tx, agent string) error {
	rows, err := tx.Query(ctx, "SELECT item,start_id FROM agent_waiting_messages WHERE agent_id=$1", agent)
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
		if _, _, err = settleWaitingMessage(ctx, tx, agent, w.start, w.item, "not_delivered", false); err != nil {
			return err
		}
	}
	return nil
}
