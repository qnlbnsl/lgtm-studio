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

// The kinds of work that a run has limits for. Every other place that sends work of an agent to another
// machine reserves ResourceRequest, too.
const (
	// resourceAgent counts the agents of a run.
	resourceAgent = "agent"
	// ResourceTest counts the test runs of the agents, from the first job of one that a machine gets to its end.
	ResourceTest = "test"
	// ResourceAction counts the action runs of the agents.
	ResourceAction = "action"
	// ResourceRequest counts what holds another machine: a test job on another machine than the agent's
	// own, and an agent on another machine than its project or the agent that started it.
	ResourceRequest = "runner_request"
)

// workLimits are the limits of a run beside the one for agents.
var workLimits = []struct {
	resource string
	wire     webv1.WorkflowLimitKind
	of       func(*webv1.Workflow) uint32
	one, all string
}{
	{ResourceTest, webv1.WorkflowLimitKind_WORKFLOW_LIMIT_KIND_TEST, (*webv1.Workflow).GetTestLimit, "test run", "test runs"},
	{ResourceAction, webv1.WorkflowLimitKind_WORKFLOW_LIMIT_KIND_ACTION, (*webv1.Workflow).GetActionLimit, "action run", "action runs"},
	{ResourceRequest, webv1.WorkflowLimitKind_WORKFLOW_LIMIT_KIND_RUNNER_REQUEST, (*webv1.Workflow).GetRunnerRequestLimit, "agent or job on other machines", "agents and jobs on other machines"},
}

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

// lockRun locks the whole tree of a run by the lock of its top run. Two writes in one tree therefore
// follow each other, also when one of them ends the runs below.
func lockRun(ctx context.Context, tx *store.Tx, runID string) error {
	var state string
	return tx.QueryRow(ctx, "SELECT state FROM workflow_runs WHERE id = (SELECT r.root_run_id FROM workflow_runs r WHERE r.id = $1) FOR UPDATE", runID).Scan(&state)
}

// saveLimits stores the limits that a run starts with.
func saveLimits(ctx context.Context, tx *store.Tx, runID string, w *webv1.Workflow) error {
	save := func(resource, place string, amount int) error {
		_, err := tx.Exec(ctx, "INSERT INTO workflow_run_limits (run_id, resource, place, amount) VALUES ($1, $2, $3, $4)", runID, resource, place, amount)
		return err
	}
	if err := save(resourceAgent, "", limitOr(w.GetAgentLimit(), DefaultAgentLimit)); err != nil {
		return err
	}
	for _, place := range w.GetAgents() {
		if err := save(resourceAgent, place.GetId(), limitOr(place.GetLimit(), DefaultPlaceLimit)); err != nil {
			return err
		}
	}
	for _, kind := range workLimits {
		if most := kind.of(w); most > 0 {
			if err := save(kind.resource, "", int(most)); err != nil {
				return err
			}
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

// done is true for a reservation v whose work is over. It reads the state of the work itself, so a restart
// or a lost message neither keeps a place nor gives it back twice.
const done = `v.released_at IS NULL AND (v.resource = 'agent' AND ` + agentDone + ` OR v.resource = 'test' AND NOT EXISTS (SELECT 1 FROM test_runs t WHERE t.id = v.holder AND t.finished_at IS NULL)
    OR v.resource = 'action' AND NOT EXISTS (SELECT 1 FROM action_runs x WHERE x.id = v.holder AND x.state <= 2)
    OR v.resource = 'runner_request' AND NOT EXISTS (SELECT 1 FROM test_jobs j WHERE j.id = v.holder AND (j.state = 'sent' OR j.stop_requested AND NOT j.stop_sent)) AND ` + agentDone + `)`

// agentDone is true for the reservation v when no agent needs it any more: the agent that holds it ended, or
// its step is over, so it does no more work of the run.
const agentDone = `NOT EXISTS (
    SELECT 1 FROM agents a JOIN workflow_assignments w ON w.agent_id = a.id
    WHERE a.id = v.holder AND a.holds_folder AND w.run_id = v.run_id AND NOT ` + workOver + `)`

// Release gives back the places of agents that ended or whose step is over, and of the other work that
// ended.
func (s *Service) Release(ctx context.Context) error {
	var projects []string
	read := func(ctx context.Context, q RowsQuerier) error {
		rows, err := q.Query(ctx, `SELECT DISTINCT r.project_id FROM workflow_reservations v JOIN workflow_runs r ON r.id = v.run_id WHERE `+done)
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
	_, err := tx.Exec(ctx, "UPDATE workflow_reservations AS v SET released_at = $1 WHERE "+done, s.now())
	return err
}

// Room locks a run and returns why one more agent of a place does not fit, or an empty text. An agent
// that holds a place already fits. away is true for an agent on another machine, which needs a place of
// that kind too. The limits of every run above the run count too.
func (s *Service) Room(ctx context.Context, tx *store.Tx, runID, place, agentID string, away bool) (string, error) {
	if err := lockRun(ctx, tx, runID); err != nil {
		return "", err
	}
	if err := s.release(ctx, tx); err != nil {
		return "", err
	}
	fits := func(resource, place, one, all string) (string, error) {
		var held string
		err := tx.QueryRow(ctx, "SELECT run_id FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL", resource, agentID).Scan(&held)
		if err == nil && held == runID || err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		return s.full(ctx, tx, runID, resource, place, one, all)
	}
	reason, err := fits(resourceAgent, place, "agent", "agents")
	if err != nil || reason != "" || !away {
		return reason, err
	}
	for _, kind := range workLimits {
		if kind.resource == ResourceRequest {
			reason, err = fits(ResourceRequest, "", kind.one, kind.all)
		}
	}
	return reason, err
}

// full returns which limit leaves no room for one more: one of the run or of a run above it.
func (s *Service) full(ctx context.Context, q RowsQuerier, runID, resource, place, one, all string) (string, error) {
	runs, err := ancestry(ctx, q, runID)
	if err != nil {
		return "", err
	}
	for _, id := range runs {
		limits, err := readLimits(ctx, q, id, resource)
		if err != nil {
			return "", err
		}
		now, err := held(ctx, q, id, resource)
		if err != nil {
			return "", err
		}
		limit, limited := limits[""]
		if limited && now[""] >= limit {
			of := "The run"
			if id != runID {
				of = "The run above this run"
			}
			return of + " has " + count(now[""], one, all) + ", which is its limit.", nil
		}
		if limit, limited := limits[place]; limited && place != "" && id == runID && now[place] >= limit {
			return "The run has " + count(now[place], one, all) + " of " + place + ", which is the limit.", nil
		}
	}
	return "", nil
}

// Reserve takes a place of a run for an agent in the caller's write, or returns why there is none. Of
// two starts for the last place exactly one gets it. A repeated call takes no second place.
func (s *Service) Reserve(ctx context.Context, tx *store.Tx, runID, place, agentID string, away bool) (string, error) {
	reason, err := s.Room(ctx, tx, runID, place, agentID, away)
	if err != nil || reason != "" {
		return reason, err
	}
	if away {
		if err := s.take(ctx, tx, runID, ResourceRequest, "", agentID); err != nil {
			return "", err
		}
	}
	return "", s.takePlace(ctx, tx, runID, place, agentID)
}

// takePlace stores that an agent holds a place of a run, without a look at the limit.
func (s *Service) takePlace(ctx context.Context, tx *store.Tx, runID, place, agentID string) error {
	return s.take(ctx, tx, runID, resourceAgent, place, agentID)
}

func (s *Service) take(ctx context.Context, tx *store.Tx, runID, resource, place, holder string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO workflow_reservations (resource, holder, run_id, place, reserved_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (resource, holder) DO UPDATE SET run_id = EXCLUDED.run_id, place = EXCLUDED.place,
    reserved_at = CASE WHEN workflow_reservations.released_at IS NULL THEN workflow_reservations.reserved_at ELSE EXCLUDED.reserved_at END, released_at = NULL`,
		resource, holder, runID, place, s.now())
	if err != nil {
		return err
	}
	return s.recordRun(ctx, tx, runID)
}

// KeepPlace takes the places of an agent that starts again. An agent whose run or step is over needs
// none. When the run is full the start is refused with the reason.
func (s *Service) KeepPlace(ctx context.Context, tx *store.Tx, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil || a == nil || a.RunID == "" || a.run.state != "open" || a.step.over {
		return err
	}
	var away bool
	err = tx.QueryRow(ctx, `SELECT a.machine_id <> p.machine_id OR a.machine_id <> coalesce(l.machine_id, p.machine_id)
FROM agents a JOIN projects p ON p.id = a.project_id LEFT JOIN agents l ON l.id = a.started_by_agent_id WHERE a.id = $1`, agentID).Scan(&away)
	if errors.Is(err, pgx.ErrNoRows) {
		// The first start of the agent took its place in this write, and the agent is stored after that.
		return nil
	}
	if err != nil {
		return err
	}
	reason, err := s.Reserve(ctx, tx, a.RunID, a.PlaceID, agentID, away)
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

// Work is something that an agent asked for and that is about to go to a machine.
type Work struct {
	// Resource is one of the kinds of limits, and Holder the identifier of the test run, the action run or
	// the test job.
	Resource, Holder string
	AgentID          string
}

// RoomForWork locks the run of an agent and returns why work of it does not fit now, or an empty text.
// Work that holds a place already fits. over is true when the work has no use any more, because the
// agent's run was stopped or the owner revoked what it works under. The caller calls HoldWork in the same
// write when it sends the work. An agent without a run has no limit.
func (s *Service) RoomForWork(ctx context.Context, tx *store.Tx, w Work) (reason string, over bool, err error) {
	a, err := lockedAssignment(ctx, tx, w.AgentID)
	if err != nil || a == nil || a.RunID == "" {
		return "", false, err
	}
	if reason := a.useless(); reason != "" {
		return reason, true, nil
	}
	if err := s.release(ctx, tx); err != nil {
		return "", false, err
	}
	var holds bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL)", w.Resource, w.Holder).Scan(&holds); err != nil || holds {
		return "", false, err
	}
	for _, kind := range workLimits {
		if kind.resource == w.Resource {
			reason, err = s.full(ctx, tx, a.RunID, w.Resource, "", kind.one, kind.all)
		}
	}
	return reason, false, err
}

// useless returns why the work that an agent asked for has no use any more, or an empty text.
func (a *Assignment) useless() string {
	if a.revoked == "" && a.run.state == "stopped" {
		return "The run of the agent that asked for it was stopped."
	}
	return a.revoked
}

// Useless returns why work that an agent of a run asked for has no use any more, or an empty text. A part
// that sent such work stops it. The work keeps its place in the run until it has ended.
func Useless(ctx context.Context, q Querier, agentID string) (string, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil || a.RunID == "" {
		return "", err
	}
	return a.useless(), nil
}

// HoldWork stores that work of an agent holds a place of its run.
func (s *Service) HoldWork(ctx context.Context, tx *store.Tx, w Work) error {
	a, err := lockedAssignment(ctx, tx, w.AgentID)
	if err != nil || a == nil || a.RunID == "" {
		return err
	}
	return s.take(ctx, tx, a.RunID, w.Resource, "", w.Holder)
}
