package checkouts

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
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

// MergeFixSprint integrates the tested commit into the project lead's checkout. The caller holds
// the project machine's lock. A nonempty refusal sentence leaves the sprint at handover.
func (s *Service) MergeFixSprint(ctx context.Context, tx *store.Tx, projectID, sprintID string) (string, error) {
	var enabled, projectBranchIsBase bool
	var leadID, projectBranch string
	var fullAction, teamID *string
	err := tx.QueryRow(ctx, `
SELECT p.auto_merge_fix, p.lead_agent_id, coalesce(p.branch, ''), p.full_run_action,
    coalesce(p.branch = p.merge_target OR p.branch = r.main_branch, false),
    (SELECT t.id FROM teams t WHERE t.project_id = p.id AND NOT t.deleted AND $2 = ANY(t.sprint_ids))
FROM projects p JOIN repositories r ON r.id = p.repository_id
WHERE p.id = $1 AND NOT p.deleted`, projectID, sprintID).
		Scan(&enabled, &leadID, &projectBranch, &fullAction, &projectBranchIsBase, &teamID)
	if err != nil || !enabled {
		return "", err
	}
	if fullAction == nil {
		return "The project has no full run configured.", nil
	}
	if projectBranchIsBase {
		return "Only the owner can merge into the repository's base branch.", nil
	}

	// A sprint assigned to the project lead's team works on the project branch itself.
	sourceID := leadID
	if teamID != nil {
		sourceID = *teamID
	}
	source, err := scanAgentCheckout(tx.QueryRow(ctx, agentCheckoutQuery+" WHERE a.id = $1 AND a.project_id = $2", sourceID, projectID))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (source.path == "" || source.branch == "")) {
		return "The fix sprint has no worktree with a branch.", nil
	}
	if err != nil {
		return "", err
	}
	status, err := s.status(ctx, source)
	if err != nil {
		return "", err
	}
	if status.GetBranch() != source.branch || (teamID == nil && source.branch != projectBranch) {
		return "The worktree is no longer on the fix sprint's branch.", nil
	}
	passed, err := actions.PassedFullRun(ctx, tx, projectID, *fullAction, source.branch, status.GetHead())
	if err != nil {
		return "", err
	}
	if !passed {
		return "The fix sprint needs a passing full run on its current commit.", nil
	}
	if teamID == nil {
		return "", nil
	}

	lead, err := scanAgentCheckout(tx.QueryRow(ctx, agentCheckoutQuery+" WHERE a.id = $1 AND a.project_id = $2", leadID, projectID))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (lead.path == "" || projectBranch == "" || lead.branch != projectBranch ||
		lead.machineID != source.machineID || lead.branch == source.branch)) {
		return "The project lead has no worktree on the project branch to integrate into.", nil
	}
	if err != nil {
		return "", err
	}
	destination, err := s.status(ctx, lead)
	if err != nil {
		return "", err
	}
	if destination.GetBranch() != projectBranch {
		return "The project lead's worktree is no longer on the project branch.", nil
	}
	if len(destination.GetChanges()) > 0 || destination.GetMerge() != nil {
		return sentenceDirty, nil
	}

	var git settings.GitChoice
	if reader, ok := gitChoices.Load(s); ok && reader.(settings.GitReader) != nil {
		git, err = reader.(settings.GitReader)(ctx, tx, projectID)
		if err != nil {
			return "", err
		}
	}
	result, err := s.run(ctx, call{checkout: lead, own: overrides{linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY: sentenceDirty}},
		func(call *linkv1.MachineCall) {
			call.Changes = true
			call.Kind = &linkv1.MachineCall_GitMergeRef{GitMergeRef: &linkv1.GitMergeRef{
				Ref: status.GetHead(), NoFastForward: true, Message: mergeMessage(source.branch),
				Identity: git.Identity, RemoveCredits: git.RemoveCredits,
			}}
		})
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return sentenceDirty, nil
	}
	if err != nil {
		return "", err
	}
	switch result.Reply.GetGitMergeRef().GetOutcome() {
	case linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED, linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_UP_TO_DATE:
		return "", nil
	case linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS:
		return "The fix sprint's merge has conflicts in the project lead's worktree.", nil
	default:
		return "", wrongReply()
	}
}
