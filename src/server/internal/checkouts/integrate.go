package checkouts

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The blockers of an integration, each a fixed sentence.
const (
	blockerTeamWorking = "An agent of the team is working."
	blockerTaskOpen    = "A task of the team is claimed or in review."
	blockerLeadWorking = "The project lead is working."
	blockerLeadChanges = "The project lead's worktree has uncommitted changes."
)

// integration is a team's branch and the project lead's worktree that it merges into.
type integration struct {
	team, lead checkout
	blockers   []string
}

// readIntegration finds the team's and the lead's checkouts and the blockers that the server
// checks: a working agent of the team, a claimed or reviewed task of the team's sprints, and a
// working project lead. Then the lead's machine checks the lead's worktree for a change.
func (s *Service) readIntegration(ctx context.Context, teamID string) (integration, error) {
	if !validIdentifier(teamID) {
		return integration{}, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	var leadID string
	var teamWorking, taskOpen, missing bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		err := tx.QueryRow(ctx, `
SELECT p.lead_agent_id,
    EXISTS (SELECT FROM agents a WHERE (a.id = t.id OR a.started_by_agent_id = t.id) AND a.state = 'working'),
    EXISTS (SELECT FROM tasks k WHERE k.sprint_id = ANY (t.sprint_ids) AND k.state IN ('claimed', 'review'))
FROM teams t JOIN projects p ON p.id = t.project_id
WHERE t.id = $1 AND NOT t.deleted`, teamID).Scan(&leadID, &teamWorking, &taskOpen)
		if errors.Is(err, pgx.ErrNoRows) {
			missing = true
			return nil
		}
		return err
	})
	if err != nil {
		return integration{}, publicerr.OrUnreachable(err)
	}
	if missing {
		return integration{}, refuse(connect.CodeNotFound, sentenceNoTeam)
	}
	team, err := s.resolve(ctx, &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: teamID}})
	if err != nil || team.branch == "" {
		return integration{}, refuse(connect.CodeFailedPrecondition, sentenceNoTeamBranch)
	}
	lead, err := s.resolve(ctx, &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: leadID}})
	if err != nil {
		return integration{}, refuse(connect.CodeFailedPrecondition, sentenceNoLeadWorktree)
	}
	found := integration{team: team, lead: lead}
	if teamWorking {
		found.blockers = append(found.blockers, blockerTeamWorking)
	}
	if taskOpen {
		found.blockers = append(found.blockers, blockerTaskOpen)
	}
	if lead.agentState == "working" {
		found.blockers = append(found.blockers, blockerLeadWorking)
	}
	status, err := s.status(ctx, lead)
	if err != nil {
		return integration{}, err
	}
	if len(status.GetChanges()) > 0 {
		found.blockers = append(found.blockers, blockerLeadChanges)
	}
	return found, nil
}

// CheckIntegration lists what blocks the integration of a team's branch into its project's branch.
func (s *gitService) CheckIntegration(ctx context.Context, req *connect.Request[lgtmv1.CheckIntegrationRequest]) (*connect.Response[lgtmv1.CheckIntegrationResponse], error) {
	found, err := s.readIntegration(ctx, req.Msg.GetTeamId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.CheckIntegrationResponse{Blockers: found.blockers}), nil
}

// IntegrateTeam merges a team lead's branch into the project lead's worktree, without fast-forward
// and without hooks. A team with a blocker is refused with "The team cannot be integrated yet."
func (s *gitService) IntegrateTeam(ctx context.Context, req *connect.Request[lgtmv1.IntegrateTeamRequest]) (*connect.Response[lgtmv1.IntegrateTeamResponse], error) {
	found, err := s.readIntegration(ctx, req.Msg.GetTeamId())
	if err != nil {
		return nil, err
	}
	if len(found.blockers) > 0 {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNotIntegrable)
	}
	result, err := s.merge(ctx, found.lead,
		call{checkout: found.lead, header: req.Header(), procedure: lgtmv1connect.GitServiceIntegrateTeamProcedure, request: req.Msg},
		&linkv1.GitMergeRef{Ref: found.team.branch, NoFastForward: true, Message: mergeMessage(found.team.branch)})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.IntegrateTeamResponse{Result: result}), nil
}
