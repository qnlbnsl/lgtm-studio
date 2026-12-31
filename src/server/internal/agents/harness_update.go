package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A start has no bundle version. An agent that started before the bundle came to
// its machine runs an older one, however the bundle got there.
func (s *Service) beginHarnessRestarts(ctx context.Context, tx *store.Tx, machine, command string) error {
	var update string
	err := tx.QueryRow(ctx, `SELECT update_id FROM harness_updates
 WHERE machine_id=$1 AND command_id=$2 AND state=1 AND step=3`, machine, command).Scan(&update)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO harness_restarts(update_id,machine_id,agent_id,start_id)
SELECT u.update_id,u.machine_id,a.id,a.start_id FROM harness_updates u
JOIN agents a ON a.machine_id=u.machine_id AND a.harness=u.harness
WHERE u.update_id=$1 AND u.machine_id=$2 AND u.bundle_since IS NOT NULL
 AND a.start_id IS NOT NULL AND a.state IN ('working','idle') AND a.holds_folder
 AND NOT a.writer_closed AND a.idle_release IS NULL AND NOT `+projects.PausedAgent("a")+`
 AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id=a.id AND i.start_id=a.start_id)
 AND coalesce(a.started_at,a.created_at)<u.bundle_since`, update, machine)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE harness_updates SET agents_total=$3,
 state=CASE WHEN $3=0 THEN 2 ELSE 1 END, ended_at=CASE WHEN $3=0 THEN clock_timestamp() END
 WHERE update_id=$1 AND machine_id=$2`, update, machine, tag.RowsAffected())
	if err != nil {
		return err
	}
	if err = harnesssettings.RecordUpdate(tx, update); err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return s.advanceHarnessRestarts(ctx, tx, machine, "", false)
}

type harnessRestart struct {
	update, agent                     string
	active, deferred, ended, eligible bool
}

// The machine lock protects one place across all harnesses. A refused stop
// waits for that agent's next tool or turn end. The sweep also retries it
// after a disconnect or a gap that raced the refusal.
func (s *Service) advanceHarnessRestarts(ctx context.Context, tx *store.Tx, machine, wake string, all bool) error {
	if s.commands == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT r.update_id,r.agent_id,r.active,r.deferred,
 a.id IS NULL OR a.machine_id<>r.machine_id OR a.writer_closed OR a.idle_release IS NOT NULL
 OR `+projects.PausedAgent("a")+` OR (i.agent_id IS NOT NULL AND i.owner_requested_by IS DISTINCT FROM $2)
 OR (a.state IN ('failed','stopped') AND (NOT r.active OR a.resume_mark IS NULL))
 OR (a.start_id IS DISTINCT FROM r.start_id AND a.state IN ('working','idle')),
 coalesce(a.state='idle' OR a.state='working' AND a.start_mode<>$3,false)
FROM harness_restarts r LEFT JOIN agents a ON a.id=r.agent_id
LEFT JOIN agent_stop_intents i ON i.machine_id=r.machine_id AND i.agent_id=r.agent_id AND i.start_id=r.start_id
WHERE r.machine_id=$1 ORDER BY r.active DESC, a.state='idle' DESC,r.agent_id`, machine, stopOwnerUpdate, modeInteractive)
	if err != nil {
		return err
	}
	work, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (harnessRestart, error) {
		var r harnessRestart
		err := row.Scan(&r.update, &r.agent, &r.active, &r.deferred, &r.ended, &r.eligible)
		return r, err
	})
	if err != nil || len(work) == 0 {
		return err
	}
	busy := false
	var candidates []string
	for _, r := range work {
		if r.ended {
			if _, err = tx.Exec(ctx, `DELETE FROM harness_restarts WHERE update_id=$1 AND machine_id=$2 AND agent_id=$3`, r.update, machine, r.agent); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE harness_updates SET agents_restarted=agents_restarted+1,
    state=CASE WHEN agents_restarted+1=agents_total THEN 2 ELSE 1 END,
    ended_at=CASE WHEN agents_restarted+1=agents_total THEN clock_timestamp() END
    WHERE update_id=$1 AND machine_id=$2`, r.update, machine); err != nil {
				return err
			}
			if err = harnesssettings.RecordUpdate(tx, r.update); err != nil {
				return err
			}
			continue
		}
		if r.active {
			busy = true
			continue
		}
		if r.deferred {
			if !all && r.agent != wake {
				continue
			}
			if _, err = tx.Exec(ctx, `UPDATE harness_restarts SET deferred=false WHERE machine_id=$1 AND agent_id=$2`, machine, r.agent); err != nil {
				return err
			}
		}
		if r.eligible {
			candidates = append(candidates, r.agent)
		}
	}
	if busy || len(candidates) == 0 {
		return nil
	}
	waits, err := s.waitsOf(ctx, tx, candidates, candidates)
	if err != nil {
		return err
	}
	for _, id := range candidates {
		if len(waits[id]) != 0 {
			continue
		}
		var start string
		if err = tx.QueryRow(ctx, `UPDATE harness_restarts SET active=true WHERE machine_id=$1 AND agent_id=$2 RETURNING start_id`, machine, id).Scan(&start); err != nil {
			return err
		}
		owner := stopOwnerUpdate
		now, err := stopRequestTime(ctx, tx)
		if err != nil {
			return err
		}
		if err = s.putStopIntent(ctx, tx, machine, id, start, false, &owner, now); err != nil {
			return err
		}
		if _, err = s.keepStoppedCheckout(ctx, tx, machine, id, start, true); err != nil {
			return err
		}
		return s.queueStopAttempt(ctx, tx, machine, stopTarget{AgentID: id, StartID: start})
	}
	return nil
}

func (s *Service) refuseHarnessRestart(ctx context.Context, tx *store.Tx, machine, agent, start, command string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM agent_stop_intents WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3
 AND command_id=$4 AND owner_requested_by=$5`, machine, agent, start, command, stopOwnerUpdate)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return s.retireStopCommand(ctx, tx, machine, agent, start, command)
	}
	if _, err = tx.Exec(ctx, `UPDATE harness_restarts SET active=false,deferred=true WHERE machine_id=$1 AND agent_id=$2 AND start_id=$3`, machine, agent, start); err != nil {
		return err
	}
	return s.advanceHarnessRestarts(ctx, tx, machine, "", false)
}
