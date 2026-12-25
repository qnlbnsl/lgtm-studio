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

// runsUnder names the run $1 and every run under it as the table tree.
const runsUnder = `WITH RECURSIVE tree (id) AS (
    SELECT id FROM workflow_runs WHERE id = $1
    UNION ALL SELECT r.id FROM workflow_runs r JOIN tree t ON r.parent_run_id = t.id)`

// held returns what a run and the runs under it hold of one kind of resource. The empty place is the
// whole, and the other places are those of the run itself.
func held(ctx context.Context, q RowsQuerier, runID, resource string) (map[string]int, error) {
	return amounts(ctx, q, runsUnder+`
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

// agentDone is true for the reservation v when its agent stopped on its machine or can never start there. The
// end of its step says nothing about that, because the agent can still work in its folder.
const agentDone = `NOT EXISTS (SELECT 1 FROM agents a WHERE a.id = v.holder AND a.holds_folder)`

// Release gives back the places of agents that stopped and of the other work that ended. Each tree of runs
// has a write of its own, because a write that holds one tree never waits for another one.
func (s *Service) Release(ctx context.Context) error {
	type tree struct{ Root, Project string }
	var trees []tree
	if err := s.read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT r.root_run_id, r.project_id FROM workflow_reservations v JOIN workflow_runs r ON r.id = v.run_id WHERE `+done+` ORDER BY r.root_run_id`)
		if err != nil {
			return err
		}
		trees, err = pgx.CollectRows(rows, pgx.RowToStructByPos[tree])
		return err
	}); err != nil {
		return err
	}
	for _, t := range trees {
		if err := s.write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := lockRun(ctx, tx, t.Root); err != nil {
				return err
			}
			if err := s.release(ctx, tx, t.Root); err != nil {
				return err
			}
			return record(tx, t.Project)
		}); err != nil {
			return err
		}
	}
	return nil
}

// release gives back what ended in the tree of a run. The caller holds the lock of the tree. The rows of
// another tree belong to the writes that hold that one.
func (s *Service) release(ctx context.Context, tx *store.Tx, runID string) error {
	_, err := tx.Exec(ctx, `UPDATE workflow_reservations AS v SET released_at = $1
WHERE v.run_id IN (SELECT r.id FROM workflow_runs r WHERE r.root_run_id = (SELECT o.root_run_id FROM workflow_runs o WHERE o.id = $2)) AND `+done, s.now(), runID)
	return err
}

// Full says what leaves no room for a start: a limit of a run, or its machine. It has no reason when there
// is room.
type Full struct {
	Reason string
	// runID, resource and place name the limit. They are empty for the machine.
	runID, resource, place string
}

// HeldBy reports whether an agent has one of the places that the start needs.
func (f Full) HeldBy(ctx context.Context, q Querier, agentID string) (holds bool, err error) {
	if f.resource == "" {
		return f.Reason != "", nil
	}
	err = q.QueryRow(ctx, runsUnder+` SELECT EXISTS (SELECT 1 FROM workflow_reservations v JOIN tree t ON t.id = v.run_id
    WHERE v.resource = $2 AND v.holder = $3 AND v.released_at IS NULL AND ($4 = '' OR v.run_id = $1 AND v.place = $4))`, f.runID, f.resource, agentID, f.place).Scan(&holds)
	return holds, err
}

// Room locks a run and returns why one more agent of a place does not fit, or nothing. An agent
// that holds a place already fits. away is true for an agent on another machine, which needs a place of
// that kind too. The limits of every run above the run count too.
func (s *Service) Room(ctx context.Context, tx *store.Tx, runID, place, agentID string, away bool) (Full, error) {
	if err := lockRun(ctx, tx, runID); err != nil {
		return Full{}, err
	}
	if err := s.release(ctx, tx, runID); err != nil {
		return Full{}, err
	}
	fits := func(resource, place, one, all string) (Full, error) {
		var held string
		err := tx.QueryRow(ctx, "SELECT run_id FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL", resource, agentID).Scan(&held)
		if err == nil && held == runID || err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Full{}, err
		}
		return s.full(ctx, tx, runID, resource, place, one, all)
	}
	full, err := fits(resourceAgent, place, "agent", "agents")
	if err != nil || full.Reason != "" || !away {
		return full, err
	}
	for _, kind := range workLimits {
		if kind.resource == ResourceRequest {
			full, err = fits(ResourceRequest, "", kind.one, kind.all)
		}
	}
	return full, err
}

// full returns which limit leaves no room for one more: one of the run or of a run above it.
func (s *Service) full(ctx context.Context, q RowsQuerier, runID, resource, place, one, all string) (Full, error) {
	runs, err := ancestry(ctx, q, runID)
	if err != nil {
		return Full{}, err
	}
	for _, id := range runs {
		limits, err := readLimits(ctx, q, id, resource)
		if err != nil {
			return Full{}, err
		}
		now, err := held(ctx, q, id, resource)
		if err != nil {
			return Full{}, err
		}
		limit, limited := limits[""]
		if limited && now[""] >= limit {
			of := "The run"
			if id != runID {
				of = "The run above this run"
			}
			return Full{of + " has " + count(now[""], one, all) + ", which is its limit.", id, resource, ""}, nil
		}
		if limit, limited := limits[place]; limited && place != "" && id == runID && now[place] >= limit {
			return Full{"The run has " + count(now[place], one, all) + " of " + place + ", which is the limit.", id, resource, place}, nil
		}
	}
	return Full{}, nil
}

// Reserve takes a place of a run for an agent in the caller's write, or returns why there is none. Of
// two starts for the last place exactly one gets it. A repeated call takes no second place.
func (s *Service) Reserve(ctx context.Context, tx *store.Tx, runID, place, agentID string, away bool) (string, error) {
	full, err := s.Room(ctx, tx, runID, place, agentID, away)
	if err != nil || full.Reason != "" {
		return full.Reason, err
	}
	return "", s.takePlaces(ctx, tx, runID, place, agentID, away)
}

// takePlaces stores that an agent holds its places of a run, without a look at the limits.
func (s *Service) takePlaces(ctx context.Context, tx *store.Tx, runID, place, agentID string, away bool) error {
	if away {
		if err := s.take(ctx, tx, runID, ResourceRequest, "", agentID); err != nil {
			return err
		}
	}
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

// KeepPlace takes the places of an agent that starts again. When the run is full the start is refused with
// the reason. The owner can start an agent whose step is over at any time, and it counts all the same. An
// agent whose run is over needs no place.
func (s *Service) KeepPlace(ctx context.Context, tx *store.Tx, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil || a == nil || a.RunID == "" || a.run.state != "open" {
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
	if a.step.over {
		return s.takePlaces(ctx, tx, a.RunID, a.PlaceID, agentID, away)
	}
	reason, err := s.Reserve(ctx, tx, a.RunID, a.PlaceID, agentID, away)
	if err != nil {
		return err
	}
	if reason != "" {
		return &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, Sentence: reason}
	}
	// The first start of the agent was cancelled before it began, and the agent does the same attempt now. A
	// note about an earlier start is over too.
	_, err = tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'working', result = '' WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND agent_id = $4 AND state IN ('blocked', 'working')",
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
// Work that holds a place already fits. The caller asks StillUseless first, and calls HoldWork in the same
// write when it sends the work. An agent without a run has no limit.
func (s *Service) RoomForWork(ctx context.Context, tx *store.Tx, w Work) (string, error) {
	a, err := lockedAssignment(ctx, tx, w.AgentID)
	if err != nil || a == nil || a.RunID == "" {
		return "", err
	}
	if err := s.release(ctx, tx, a.RunID); err != nil {
		return "", err
	}
	var holds bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL)", w.Resource, w.Holder).Scan(&holds); err != nil || holds {
		return "", err
	}
	var full Full
	for _, kind := range workLimits {
		if kind.resource == w.Resource {
			full, err = s.full(ctx, tx, a.RunID, w.Resource, "", kind.one, kind.all)
		}
	}
	return full.Reason, err
}

// Useless returns why work that an agent of a run asked for has no use any more, or an empty text: a test
// run, a proof or an action run. Work of a run that was stopped, or that lost its approval, ends also when a
// machine has it, and it keeps its place until it has ended. sent is true for such work. Work of an attempt
// that was refused or replaced ends only while no machine has any of it. Work of an accepted step goes on,
// because its result belongs to the project.
func Useless(ctx context.Context, q Querier, agentID string, sent bool) (string, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil {
		return "", err
	}
	return a.useless(ctx, q, sent)
}

// StillUseless is Useless in the write that sends the work. It locks the agent's run, so the answer holds
// until the end of that write. Everything that a server sends for an agent asks it, whatever counts it.
func (s *Service) StillUseless(ctx context.Context, tx *store.Tx, agentID string, sent bool) (string, error) {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil {
		return "", err
	}
	return a.useless(ctx, tx, sent)
}

func (a *Assignment) useless(ctx context.Context, q Querier, sent bool) (string, error) {
	switch {
	case a == nil || a.RunID == "":
		return "", nil
	case a.revoked != "":
		return a.revoked, nil
	case a.run.state == "stopped":
		return "The run of the agent that asked for it was stopped.", nil
	case sent:
		return "", nil
	}
	replaced, err := a.replaced(ctx, q)
	if err != nil || !replaced {
		return "", err
	}
	return "The step of the agent that asked for it was refused or began again.", nil
}

// replaced reports whether the attempt that an agent works for counts for nothing any more, in its own run
// or in a run above. An agent without a step works for the step of the agent that started it.
func (a *Assignment) replaced(ctx context.Context, q Querier) (bool, error) {
	step, number, err := a.workedFor(ctx, q)
	if err != nil || step == "" {
		return false, err
	}
	for run := a.RunID; ; {
		var over bool
		var parent, above *string
		var before *int
		err := q.QueryRow(ctx, `
SELECT s.state IN ('failed', 'void') OR EXISTS (SELECT 1 FROM workflow_run_steps n WHERE n.run_id = s.run_id AND n.step_id = s.step_id AND n.attempt > s.attempt),
    r.parent_run_id, r.parent_step_id, r.parent_attempt
FROM workflow_run_steps s JOIN workflow_runs r ON r.id = s.run_id WHERE s.run_id = $1 AND s.step_id = $2 AND s.attempt = $3`, run, step, number).
			Scan(&over, &parent, &above, &before)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil || over || parent == nil {
			return over, err
		}
		run, step, number = *parent, *above, *before
	}
}

// workedFor returns the step and the attempt that an agent works for: its own, or those of the nearest
// agent above it in its run that has a step. The agents of a workflow with phases have none.
func (a *Assignment) workedFor(ctx context.Context, q Querier) (step string, attempt int, err error) {
	step, attempt = a.StepID, a.Attempt
	for agent := a.AgentID; step == ""; {
		err := q.QueryRow(ctx, `SELECT v.agent_id, v.step_id, v.attempt FROM agents c JOIN workflow_assignments v ON v.agent_id = c.started_by_agent_id
WHERE c.id = $1 AND v.run_id = $2`, agent, a.RunID).Scan(&agent, &step, &attempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", 0, nil
		}
		if err != nil {
			return "", 0, err
		}
	}
	return step, attempt, nil
}

// HoldWork stores that work of an agent holds a place of its run.
func (s *Service) HoldWork(ctx context.Context, tx *store.Tx, w Work) error {
	a, err := lockedAssignment(ctx, tx, w.AgentID)
	if err != nil || a == nil || a.RunID == "" {
		return err
	}
	return s.take(ctx, tx, a.RunID, w.Resource, "", w.Holder)
}
