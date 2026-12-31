package previews

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A team can finish one sprint while still serving another. Stop only a
// known team process after its last assignment, task, viewer and capture.
const idleTeams = ` FROM import_preview_launches b JOIN previews v ON v.id=b.preview_id
 JOIN teams t ON t.id=b.agent_id AND t.project_id=v.project_id
 WHERE b.team_cleanup_at<=transaction_timestamp() AND v.state IN ('starting','running')
 AND EXISTS (SELECT 1 FROM sprints sp WHERE sp.project_id=v.project_id
   AND (sp.id=b.sprint_id OR sp.id=ANY(t.sprint_ids)))
 AND NOT EXISTS (SELECT 1 FROM sprints sp WHERE sp.project_id=v.project_id
   AND (sp.id=b.sprint_id OR sp.id=ANY(t.sprint_ids))
   AND (sp.phase_id<>'done' OR EXISTS (SELECT 1 FROM tasks task WHERE task.sprint_id=sp.id AND task.state='claimed')))
`

type cleanupCandidate struct{ ID, Machine, Project, Launch string }

func (s *Service) sweepTeams(ctx context.Context) error {
	var candidates []cleanupCandidate
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, "SELECT v.id,v.machine_id,v.project_id,b.launch_id"+idleTeams+" ORDER BY v.machine_id,v.id")
		if err != nil {
			return err
		}
		candidates, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cleanupCandidate])
		return err
	})
	if err != nil {
		return err
	}
	var failures error
	for _, c := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return s.retireTeam(ctx, tx, c)
		})
		failures = errors.Join(failures, err)
	}
	return failures
}

func (s *Service) retireTeam(ctx context.Context, tx *store.Tx, c cleanupCandidate) error {
	// A tool already holds the machine before asking for its project.
	// Skip project and preview rows held by concurrent starts or stops.
	online, err := s.options.Held(ctx, tx, c.Machine)
	if err != nil || !online {
		return err
	}
	var now time.Time
	err = tx.QueryRow(ctx, "SELECT transaction_timestamp() FROM projects WHERE id=$1 FOR UPDATE SKIP LOCKED", c.Project).Scan(&now)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var id string
	err = tx.QueryRow(ctx, `SELECT v.id FROM previews v JOIN import_preview_launches b ON b.preview_id=v.id
 WHERE v.id=$1 AND v.machine_id=$2 AND v.project_id=$3 AND b.launch_id=$4 FOR UPDATE SKIP LOCKED`,
		c.ID, c.Machine, c.Project, c.Launch).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.options.Display != nil && s.options.Display.HasPreview(id) {
		return nil
	}
	if pending, err := pendingPreview(ctx, tx, c.Project, id); err != nil || pending {
		return err
	}
	// A sprint may have reopened during the sweep. Check all conditions at
	// retirement and retry only after the previous stop command has expired.
	result, err := tx.Exec(ctx, `UPDATE import_preview_launches SET superseded=true,team_retiring=true,team_cleanup_at=$3
 WHERE preview_id=$1 AND launch_id=$2 AND preview_id IN (SELECT v.id`+idleTeams+` AND v.id=$1)`,
		id, c.Launch, now.Add(commandLife))
	if err != nil || result.RowsAffected() == 0 {
		return err
	}
	return s.enqueueStop(ctx, tx, record{id: id, machineID: c.Machine})
}

// A list without an explicit preview reuses one from an earlier capture.
func pendingPreview(ctx context.Context, tx *store.Tx, project, id string) (bool, error) {
	rows, err := tx.Query(ctx, "SELECT request FROM ui_lists WHERE project_id=$1 AND status='queued'", project)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var in agentactions.UIList
		if json.Unmarshal(raw, &in) != nil || in.Preview == "" || in.Preview == id {
			return true, nil
		}
	}
	return false, rows.Err()
}

// HoldForCapture serializes new lists with team retirement. An implicit
// check can refer to any active preview through its saved capture.
func HoldForCapture(ctx context.Context, tx *store.Tx, project, id string) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT b.team_retiring FROM import_preview_launches b JOIN previews v ON v.id=b.preview_id
 WHERE v.project_id=$1 AND ($2='' OR v.id=$2) AND v.state IN ('starting','running')
 AND b.team_cleanup_at IS NOT NULL ORDER BY b.preview_id FOR UPDATE OF b`, project, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var retired bool
		if err := rows.Scan(&retired); err != nil {
			return false, err
		}
		if retired && id != "" {
			return false, nil
		}
	}
	return true, rows.Err()
}

// The preview row is held while checking whether the current team launch is retiring.
func checkNotRetiring(ctx context.Context, tx *store.Tx, id string) error {
	var retiring bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM import_preview_launches WHERE preview_id=$1 AND team_retiring)", id).Scan(&retiring); err != nil {
		return err
	}
	if retiring {
		return errNotRunning
	}
	return nil
}
