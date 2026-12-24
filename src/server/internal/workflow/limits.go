package workflow

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// resourceAgent is the kind of limit that counts the agents of a run. The tables also know test runs,
// action runs and requests to machines, which nothing reserves yet.
const resourceAgent = "agent"

// ancestry returns a run and the runs above it, from the top one to the run itself.
func ancestry(ctx context.Context, q Querier, runID string) ([]string, error) {
	list := []string{runID}
	for id := runID; ; {
		var parent *string
		if err := q.QueryRow(ctx, "SELECT parent_run_id FROM workflow_runs WHERE id = $1", id).Scan(&parent); err != nil {
			return nil, err
		}
		if parent == nil {
			slices.Reverse(list)
			return list, nil
		}
		id = *parent
		list = append(list, id)
	}
}

// lockRun locks a run and every run above it, from the top one down. Two writes in one tree of runs
// therefore never wait for each other in a circle.
func lockRun(ctx context.Context, tx *store.Tx, runID string) error {
	runs, err := ancestry(ctx, tx, runID)
	if err != nil {
		return err
	}
	for _, id := range runs {
		var state string
		if err := tx.QueryRow(ctx, "SELECT state FROM workflow_runs WHERE id = $1 FOR UPDATE", id).Scan(&state); err != nil {
			return err
		}
	}
	return nil
}

// checkParents refuses a run whose parent is no longer on the attempt that started the run.
func checkParents(ctx context.Context, q Querier, r run) error {
	for parent, step, attempt := r.parentRun, r.parentStep, r.parentAttempt; parent != ""; {
		var state, stepState string
		var nextParent, nextStep *string
		var nextAttempt *int
		if err := q.QueryRow(ctx, `
SELECT r.state, coalesce(s.state, ''), r.parent_run_id, r.parent_step_id, r.parent_attempt FROM workflow_runs r
LEFT JOIN workflow_run_steps s ON s.run_id = r.id AND s.step_id = $2 AND s.attempt = $3 WHERE r.id = $1`, parent, step, attempt).
			Scan(&state, &stepState, &nextParent, &nextStep, &nextAttempt); err != nil {
			return err
		}
		if state != "open" || stepState != "working" {
			return errStepNotCurrent
		}
		if nextParent == nil {
			return nil
		}
		parent, step, attempt = *nextParent, *nextStep, *nextAttempt
	}
	return nil
}

// saveLimits stores the limits that a run starts with.
func saveLimits(ctx context.Context, tx *store.Tx, runID string, w *webv1.Workflow) error {
	save := func(place string, amount int) error {
		_, err := tx.Exec(ctx, "INSERT INTO workflow_run_limits (run_id, resource, place, amount) VALUES ($1, $2, $3, $4)", runID, resourceAgent, place, amount)
		return err
	}
	if err := save("", limitOr(w.GetAgentLimit(), DefaultAgentLimit)); err != nil {
		return err
	}
	for _, place := range w.GetAgents() {
		if err := save(place.GetId(), limitOr(place.GetLimit(), DefaultPlaceLimit)); err != nil {
			return err
		}
	}
	return nil
}

// readLimits returns the limits of a run for one kind of resource, by place.
func readLimits(ctx context.Context, q RowsQuerier, runID, resource string) (map[string]int, error) {
	return amounts(ctx, q, "SELECT place, amount FROM workflow_run_limits WHERE run_id = $1 AND resource = $2", runID, resource)
}

// held returns what a run and the runs under it hold of one kind of resource. The empty place is the
// whole, and the other places are those of the run itself.
func held(ctx context.Context, q RowsQuerier, runID, resource string) (map[string]int, error) {
	return amounts(ctx, q, `
WITH RECURSIVE tree (id) AS (
    SELECT id FROM workflow_runs WHERE id = $1
    UNION ALL SELECT r.id FROM workflow_runs r JOIN tree t ON r.parent_run_id = t.id)
SELECT '', count(*) FROM workflow_reservations v JOIN tree t ON t.id = v.run_id WHERE v.resource = $2 AND v.released_at IS NULL
UNION ALL SELECT place, count(*) FROM workflow_reservations WHERE run_id = $1 AND resource = $2 AND released_at IS NULL AND place <> '' GROUP BY place`,
		runID, resource)
}

func amounts(ctx context.Context, q RowsQuerier, query string, args ...any) (map[string]int, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := map[string]int{}
	for rows.Next() {
		var place string
		var amount int
		if err := rows.Scan(&place, &amount); err != nil {
			return nil, err
		}
		list[place] = amount
	}
	return list, rows.Err()
}

// agentDone is true for the reservation v of an agent that no longer needs its place: it ended, or its
// step is over, so it does no more work of the run.
const agentDone = `v.resource = 'agent' AND v.released_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM agents a JOIN workflow_assignments w ON w.agent_id = a.id
    WHERE a.id = v.holder AND a.holds_folder AND w.run_id = v.run_id AND NOT EXISTS (SELECT 1 FROM workflow_run_steps s
        WHERE s.run_id = w.run_id AND s.step_id = w.step_id AND s.attempt = w.attempt AND s.state IN ('done', 'failed', 'void')))`

// ReleaseAgents gives back the places of agents that ended or whose step is over. It reads the state
// of the agents, so a stop during a restart of the server is not missed.
func (s *Service) ReleaseAgents(ctx context.Context) error {
	var projects []string
	read := func(ctx context.Context, q RowsQuerier) error {
		rows, err := q.Query(ctx, `SELECT DISTINCT r.project_id FROM workflow_reservations v JOIN workflow_runs r ON r.id = v.run_id WHERE `+agentDone)
		if err != nil {
			return err
		}
		projects, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}
	if err := s.read(ctx, func(ctx context.Context, tx *store.ReadTx) error { return read(ctx, tx) }); err != nil || len(projects) == 0 {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := read(ctx, tx); err != nil {
			return err
		}
		if err := s.release(ctx, tx); err != nil {
			return err
		}
		for _, id := range projects {
			if err := record(tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) release(ctx context.Context, tx *store.Tx) error {
	_, err := tx.Exec(ctx, "UPDATE workflow_reservations AS v SET released_at = $1 WHERE "+agentDone, s.now())
	return err
}

// Room locks a run and returns why one more agent of a place does not fit, or an empty text. An agent
// that holds a place already fits. The limits of every run above the run count too.
func (s *Service) Room(ctx context.Context, tx *store.Tx, runID, place, agentID string) (string, error) {
	if err := lockRun(ctx, tx, runID); err != nil {
		return "", err
	}
	if err := s.release(ctx, tx); err != nil {
		return "", err
	}
	var held string
	err := tx.QueryRow(ctx, "SELECT run_id FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL", resourceAgent, agentID).Scan(&held)
	if err == nil && held == runID || err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	return s.full(ctx, tx, runID, place)
}

func (s *Service) full(ctx context.Context, q RowsQuerier, runID, place string) (string, error) {
	runs, err := ancestry(ctx, q, runID)
	if err != nil {
		return "", err
	}
	for _, id := range runs {
		limits, err := readLimits(ctx, q, id, resourceAgent)
		if err != nil {
			return "", err
		}
		now, err := held(ctx, q, id, resourceAgent)
		if err != nil {
			return "", err
		}
		limit, limited := limits[""]
		if limited && now[""] >= limit {
			of := "The run"
			if id != runID {
				of = "The run that this run belongs to"
			}
			return of + " has " + count(now[""], "agent", "agents") + ", which is its limit.", nil
		}
		if limit, limited := limits[place]; limited && id == runID && now[place] >= limit {
			return "The run has " + count(now[place], "agent", "agents") + " of " + place + ", which is the limit.", nil
		}
	}
	return "", nil
}

// Reserve takes a place of a run for an agent in the caller's write, or returns why there is none. Of
// two starts for the last place exactly one gets it. A repeated call takes no second place.
func (s *Service) Reserve(ctx context.Context, tx *store.Tx, runID, place, agentID string) (string, error) {
	reason, err := s.Room(ctx, tx, runID, place, agentID)
	if err != nil || reason != "" {
		return reason, err
	}
	return "", s.takePlace(ctx, tx, runID, place, agentID)
}

// takePlace stores that an agent holds a place of a run, without a look at the limit.
func (s *Service) takePlace(ctx context.Context, tx *store.Tx, runID, place, agentID string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO workflow_reservations (resource, holder, run_id, place, reserved_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (resource, holder) DO UPDATE SET run_id = EXCLUDED.run_id, place = EXCLUDED.place,
    reserved_at = CASE WHEN workflow_reservations.released_at IS NULL THEN workflow_reservations.reserved_at ELSE EXCLUDED.reserved_at END, released_at = NULL`,
		resourceAgent, agentID, runID, place, s.now())
	if err != nil {
		return err
	}
	return s.recordRun(ctx, tx, runID)
}

// KeepPlace takes the place of an agent that starts again. An agent whose run or step is over needs
// none. When the run is full the start is refused with the reason.
func (s *Service) KeepPlace(ctx context.Context, tx *store.Tx, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil || a == nil || a.RunID == "" || a.run.state != "open" || a.step.over {
		return err
	}
	reason, err := s.Reserve(ctx, tx, a.RunID, a.PlaceID, agentID)
	if err != nil {
		return err
	}
	if reason != "" {
		return &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, Sentence: reason}
	}
	// The first start of the agent was cancelled before it began, and the agent does the same attempt now.
	_, err = tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'working', result = '' WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND agent_id = $4 AND state = 'blocked'",
		a.RunID, a.StepID, a.Attempt, agentID)
	return err
}
