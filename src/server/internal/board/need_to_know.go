package board

import (
	"context"
	"errors"
	"slices"
	"sync"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A team's need-to-know. Stage 2, part 9, sprint I.
//
// Each team has a switch, which a new team takes from the default of the service's settings. With
// it on, a worker of the team posts only to its lead, to its paired worker, or to the owner, and
// never to the whole team. A builder and a test writer of the same team are a pair: the build
// loop's test-first work joins them. A direct channel is readable only by its members in every
// team, and the owner reads every channel and every agent's conversation.

// NeedToKnowDefault returns the need-to-know of a new team: ServiceSettings.need_to_know of the
// settings record. The application wires it to the Settings part.
type NeedToKnowDefault func(ctx context.Context, q machines.Querier) (bool, error)

// needToKnowDefaults holds the default function of each Board. It lives here and not in Board,
// because Board's file belongs to another work item.
var needToKnowDefaults sync.Map

// SetNeedToKnowDefault installs the function that gives a new team its need-to-know. Call it once,
// before the server serves. Without it, a new team's need-to-know is off.
func (b *Board) SetNeedToKnowDefault(read NeedToKnowDefault) { needToKnowDefaults.Store(b, read) }

func (b *Board) needToKnowDefault(ctx context.Context, q querier) (bool, error) {
	if read, ok := needToKnowDefaults.Load(b); ok {
		return read.(NeedToKnowDefault)(ctx, q)
	}
	return false, nil
}

// teamNeedToKnow returns the need-to-know of a lead's team: its stored switch, or the default for
// a team that has none yet.
func (b *Board) teamNeedToKnow(ctx context.Context, q querier, teamID string) (bool, error) {
	var on bool
	err := q.QueryRow(ctx, "SELECT need_to_know FROM team_need_to_know WHERE team_id = $1", teamID).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return b.needToKnowDefault(ctx, q)
	}
	return on, err
}

// keepNeedToKnow stores the default need-to-know of a team that has no switch yet.
func (b *Board) keepNeedToKnow(ctx context.Context, tx *store.Tx, projectID, teamID string) error {
	on, err := b.needToKnowDefault(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO team_need_to_know (team_id, project_id, need_to_know) VALUES ($1, $2, $3) ON CONFLICT (team_id) DO NOTHING`,
		teamID, projectID, on)
	return err
}

// TeamJoined runs in the write that starts a worker. It makes the channel of the worker's team, as
// TeamChanged does, and fixes the team's need-to-know from the default when the team has none: the
// project lead's team is made with its first worker.
func (b *Board) TeamJoined(ctx context.Context, tx *store.Tx, workerID string) error {
	if err := TeamChanged(ctx, tx, workerID); err != nil {
		return err
	}
	worker, err := ReadAgent(ctx, tx, workerID)
	if err != nil {
		return err
	}
	team := teamOf(worker)
	if team == "" {
		return nil
	}
	return b.keepNeedToKnow(ctx, tx, worker.ProjectID, team)
}

// paired reports whether two workers of one team are a pair: a builder and a test writer.
func paired(one, other Agent) bool {
	roles := []string{one.Role, other.Role}
	return teamOf(one) == teamOf(other) && slices.Contains(roles, "builder") && slices.Contains(roles, "test_writer")
}

var errNeedToKnow = unreachable("Your team is need-to-know. A worker posts only to its lead, its paired worker or the owner, one at a time.")

// checkNeedToKnow refuses a worker's post that a need-to-know team does not allow: a post to the
// team, to more than one agent, or to an agent that is neither the worker's lead nor its paired
// worker. It reports whether the rule holds for the caller, so that the post goes to a direct
// channel and not to the team's channel, which every member reads. A lead's post is never refused.
func (b *Board) checkNeedToKnow(ctx context.Context, q querier, caller Agent, toTeam bool, toAgents []string) (bool, error) {
	if caller.IsLead() {
		return false, nil
	}
	on, err := b.teamNeedToKnow(ctx, q, teamOf(caller))
	if err != nil || !on {
		return false, err
	}
	if toTeam || len(toAgents) > 1 {
		return true, errNeedToKnow
	}
	for _, id := range toAgents {
		if id == caller.LeadID {
			continue
		}
		other, err := ReadAgent(ctx, q, id)
		if err != nil {
			return true, err
		}
		if !paired(caller, other) {
			return true, errNeedToKnow
		}
	}
	return true, nil
}

// ownerSetNeedToKnow sets the need-to-know of a team. A deleted team refuses it.
func (b *Board) ownerSetNeedToKnow(ctx context.Context, tx *store.Tx, teamID string, on bool) (string, error) {
	var projectID string
	var deleted bool
	err := tx.QueryRow(ctx, "SELECT project_id, deleted FROM teams WHERE id = $1", teamID).Scan(&projectID, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		// The project lead's team has no row in teams, and its identifier is its lead's.
		deleted = false
		err = tx.QueryRow(ctx, "SELECT id FROM projects WHERE lead_agent_id = $1", teamID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ownerError{codeNotFound, "The team was not found."}
		}
	}
	if err != nil {
		return "", err
	}
	p, found, err := b.lockProject(ctx, tx, projectID, false)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	if deleted {
		return "", ownerError{codeFailedPrecondition, "The team was deleted."}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO team_need_to_know (team_id, project_id, need_to_know) VALUES ($1, $2, $3)
ON CONFLICT (team_id) DO UPDATE SET need_to_know = EXCLUDED.need_to_know`, teamID, p.ID, on); err != nil {
		return "", err
	}
	return teamID, recordTeam(tx, p.ID, teamID)
}

// SetTeamNeedToKnow sets the need-to-know switch of a team. A deleted team returns
// failed_precondition.
func (s *Service) SetTeamNeedToKnow(ctx context.Context, req *connect.Request[webv1.SetTeamNeedToKnowRequest]) (*connect.Response[webv1.SetTeamNeedToKnowResponse], error) {
	if !validID(req.Msg.GetTeamId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceSetTeamNeedToKnowProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerSetNeedToKnow(ctx, tx, req.Msg.GetTeamId(), req.Msg.GetOn())
		})
	if err != nil {
		return nil, err
	}
	team, err := readRecord(ctx, s, id, s.board.loadTeam)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.SetTeamNeedToKnowResponse{Team: team}), nil
}
