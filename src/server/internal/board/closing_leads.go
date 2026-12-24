package board

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// DoneLead is a lead whose work is done.
type DoneLead struct {
	Machine, ID, State string
	// Finished is true for the lead of a finished project that no lead was asked about since.
	Finished bool
	// MachineGone is true when the machine of the lead was removed.
	MachineGone   bool
	role, project string
	repository    bool
}

// CloseLeads passes each lead whose work is done to finish, one write for each. A project lead is
// done when its project reached a done phase, and a team lead when every sprint of its team did. A
// repository agent has no phase. It is done when it answered its last message, waits for no answer
// and no worker, and has been quiet since the time quiet. finish_import closes an import lead itself.
// The leads are idle, except the lead of a finished project that ended before it was asked. owes
// filters the other leads before any of them is locked.
func (b *Board) CloseLeads(ctx context.Context, quiet time.Time, owes func(context.Context, machines.Querier, string) (bool, error), finish func(context.Context, *store.Tx, DoneLead) error) error {
	var due []DoneLead
	if err := b.db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		leads, err := doneLeads(ctx, q, quiet, "")
		if err != nil {
			return err
		}
		for _, l := range leads {
			if l.Finished {
				due = append(due, l)
			} else if owed, err := owes(ctx, q, l.ID); err != nil {
				return err
			} else if owed {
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
			_, err := b.registry.Lock(ctx, tx, l.Machine)
			gone := errors.Is(err, machines.ErrNoMachine)
			if err != nil && !gone {
				return err
			}
			still, err := doneLeads(ctx, tx, quiet, l.ID)
			if err != nil || len(still) == 0 {
				return err
			}
			still[0].MachineGone = gone
			return finish(ctx, tx, still[0])
		}); err != nil {
			slog.WarnContext(ctx, "A lead whose work is done errored.", "agent", l.ID, "error", err.Error())
			failure = err
		}
	}
	return failure
}

// doneLeads lists the leads whose work is done, or only the one of the identifier. A project that
// finished before recording was switched on, and a lead without a turn since then, owe nothing.
func doneLeads(ctx context.Context, q querier, quiet time.Time, agentID string) ([]DoneLead, error) {
	rows, err := q.Query(ctx, `
SELECT machine_id, id, state, finished, role, project_id, repository FROM (
    SELECT a.machine_id, a.id, a.state, a.role, a.project_id, coalesce(p.kind,'')='repository' AS repository,
        a.role='lead' AND p.kind IS DISTINCT FROM 'repository' AND EXISTS (SELECT 1 FROM project_stages g
            JOIN session_report_settings s ON s.id=1 AND s.enabled AND g.phase_entered_at>=s.enabled_at
            JOIN thread_items u ON u.agent_id=a.id AND u.number=a.last_turn AND coalesce(u.turn_opened_at,u.began_at)>=s.enabled_at
            WHERE g.project_id=p.id AND NOT EXISTS (SELECT 1 FROM session_closings o JOIN agents l ON l.id=o.agent_id
                WHERE o.project_id=p.id AND l.role='lead' AND o.updated_at>=g.phase_entered_at)) AS finished,
        a.state='idle' AND a.active_turn IS NULL AND NOT p.archived
            AND (p.kind IS DISTINCT FROM 'repository' OR coalesce(a.last_output_at,a.created_at)<=$2
                AND (a.last_answer_turn=a.last_turn OR EXISTS (SELECT 1 FROM session_closings o WHERE o.agent_id=a.id AND o.ask_turn=a.last_turn))
                AND NOT EXISTS (SELECT 1 FROM posts q WHERE q.author_agent_id=a.id AND q.status=2)
                AND NOT EXISTS (SELECT 1 FROM agents w WHERE w.started_by_agent_id=a.id AND w.project_id=a.project_id AND w.state NOT IN ('stopped','failed')
                    AND w.role IN ('builder','test_writer','reviewer','explorer','team_lead')))
            AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id=a.id)
            AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id=a.id)
            AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id=a.id) AS idle
    FROM agents a JOIN projects p ON p.id=a.project_id
    WHERE ($3='' OR a.id=$3) AND p.kind IS DISTINCT FROM 'import' AND NOT p.deleted
        AND (a.state='idle' OR a.state IN ('stopped','failed') AND a.resume_mark IS NULL)
        AND (a.role='lead' AND p.lead_agent_id=a.id
            OR a.role='team_lead' AND EXISTS (SELECT 1 FROM teams t WHERE t.id=a.id AND NOT t.deleted AND cardinality(t.sprint_ids)>0
                AND NOT EXISTS (SELECT 1 FROM sprints s WHERE s.id=ANY(t.sprint_ids) AND s.lane<>$1)))
) AS leads WHERE idle OR finished AND state<>'idle' ORDER BY id`, int32(webv1.SprintLane_SPRINT_LANE_DONE), quiet, agentID)
	if err != nil {
		return nil, err
	}
	leads, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (l DoneLead, err error) {
		return l, row.Scan(&l.Machine, &l.ID, &l.State, &l.Finished, &l.role, &l.project, &l.repository)
	})
	if err != nil {
		return nil, err
	}
	var done []DoneLead
	for _, l := range leads {
		ok := l.role == roleTeamLead || l.repository
		if !ok {
			if ok, err = projectDone(ctx, q, l.project); err != nil {
				if agentID != "" || ctx.Err() != nil {
					return nil, err
				}
				// The workflow of one project that cannot be read keeps no other lead open.
				slog.WarnContext(ctx, "The phase of a project could not be read.", "project", l.project, "error", err.Error())
				continue
			}
		}
		if ok {
			done = append(done, l)
		}
	}
	return done, nil
}

func projectDone(ctx context.Context, q querier, projectID string) (bool, error) {
	stage, ok, err := readStage(ctx, q, projectID)
	if err != nil || !ok {
		return false, err
	}
	w, err := workflow.Kept(ctx, q, stage.Workflow)
	if err != nil {
		return false, err
	}
	return workflow.Phase(w, stage.PhaseID).GetLane() == webv1.SprintLane_SPRINT_LANE_DONE, nil
}
