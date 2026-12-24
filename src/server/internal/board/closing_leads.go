package board

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// CloseLeads passes each idle lead whose work is done to finish, one write for each. A project lead
// is done when its project reached a done phase, and a team lead when every sprint of its team did. A
// repository agent has no phase. It is done when it answered its last message, waits for no answer
// and no worker, and has been quiet since the time quiet. finish_import closes an import lead itself.
// owes filters the leads before any of them is locked.
func (b *Board) CloseLeads(ctx context.Context, quiet time.Time, owes func(context.Context, machines.Querier, string) (bool, error), finish func(context.Context, *store.Tx, string, string) error) error {
	type lead struct{ Machine, ID string }
	var due []lead
	if err := b.db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, "SELECT a.machine_id, a.id"+idleLeads+" ORDER BY a.id", int32(webv1.SprintLane_SPRINT_LANE_DONE), quiet)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[lead])
		if err != nil {
			return err
		}
		for _, l := range list {
			owed, err := owes(ctx, q, l.ID)
			if err != nil {
				return err
			}
			if !owed {
				continue
			}
			if done, err := leadDone(ctx, q, l.ID, quiet); err != nil {
				return err
			} else if done {
				due = append(due, l)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var failure error
	for _, l := range due {
		if err := b.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := b.registry.Lock(ctx, tx, l.Machine); err != nil {
				return err
			}
			if done, err := leadDone(ctx, tx, l.ID, quiet); err != nil || !done {
				return err
			}
			return finish(ctx, tx, l.Machine, l.ID)
		}); err != nil {
			failure = err
		}
	}
	return failure
}

const idleLeads = ` FROM agents a JOIN projects p ON p.id=a.project_id
 WHERE a.state='idle' AND a.active_turn IS NULL AND p.kind IS DISTINCT FROM 'import'
 AND NOT p.archived AND NOT p.deleted
 AND (p.kind IS DISTINCT FROM 'repository' OR coalesce(a.last_output_at,a.created_at)<=$2
  AND (a.last_answer_turn=a.last_turn OR EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.ask_turn=a.last_turn))
  AND NOT EXISTS (SELECT 1 FROM posts q WHERE q.author_agent_id=a.id AND q.status=2)
  AND NOT EXISTS (SELECT 1 FROM agents w WHERE w.started_by_agent_id=a.id AND w.project_id=a.project_id AND w.state NOT IN ('stopped','failed')
   AND w.role IN ('builder','test_writer','reviewer','explorer','team_lead')))
 AND (a.role='lead' AND p.lead_agent_id=a.id OR a.role='team_lead' AND EXISTS (SELECT 1 FROM teams t WHERE t.id=a.id AND NOT t.deleted AND cardinality(t.sprint_ids)>0
  AND NOT EXISTS (SELECT 1 FROM sprints s WHERE s.id=ANY(t.sprint_ids) AND s.lane<>$1)))
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id=a.id)
 AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id=a.id)
 AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id=a.id)`

func leadDone(ctx context.Context, q querier, agentID string, quiet time.Time) (bool, error) {
	rows, err := q.Query(ctx, "SELECT a.role, a.project_id, coalesce(p.kind,'')"+idleLeads+" AND a.id=$3", int32(webv1.SprintLane_SPRINT_LANE_DONE), quiet, agentID)
	if err != nil {
		return false, err
	}
	type idle struct{ Role, Project, Kind string }
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[idle])
	if err != nil || len(found) == 0 {
		return false, err
	}
	if found[0].Role == roleTeamLead || found[0].Kind == "repository" {
		return true, nil
	}
	stage, ok, err := readStage(ctx, q, found[0].Project)
	if err != nil || !ok {
		return false, err
	}
	w, err := workflow.Kept(ctx, q, stage.Workflow)
	if err != nil {
		return false, err
	}
	return workflow.Phase(w, stage.PhaseID).GetLane() == webv1.SprintLane_SPRINT_LANE_DONE, nil
}
