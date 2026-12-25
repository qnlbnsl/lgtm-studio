package workflow

import (
	"context"
	"errors"
	"slices"
	"strconv"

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
        AND NOT EXISTS (SELECT 1 FROM test_jobs j WHERE j.run_id = v.holder AND j.left_running)
    OR v.resource = 'action' AND NOT EXISTS (SELECT 1 FROM action_runs x WHERE x.id = v.holder AND x.state <= 2)
    OR v.resource = 'runner_request' AND NOT EXISTS (SELECT 1 FROM test_jobs j WHERE j.id = v.holder AND (j.state = 'sent' OR j.left_running)) AND ` + agentDone + `)`

// agentDone is true for the reservation v when its agent stopped on its machine or can never start there. The
// end of its step says nothing about that, because the agent can still work in its folder. An agent that
// starts again by itself after a restart of its machine keeps its place for that.
const agentDone = `NOT EXISTS (SELECT 1 FROM agents a WHERE a.id = v.holder AND (a.holds_folder OR a.resume_mark IS NOT NULL))`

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
// the reason, also when the step of the agent is over or when its run is over and the top run goes on. An
// agent that holds its place already fits. An agent whose top run is over needs no place.
func (s *Service) KeepPlace(ctx context.Context, tx *store.Tx, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil || a == nil || a.RunID == "" {
		return err
	}
	var top string
	if err := tx.QueryRow(ctx, "SELECT t.state FROM workflow_runs r JOIN workflow_runs t ON t.id = r.root_run_id WHERE r.id = $1", a.RunID).Scan(&top); err != nil || top != "open" {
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
	if a.step.over || a.run.state != "open" {
		return nil
	}
	// The first start of the agent was cancelled before it began, and the agent does the same attempt now. A
	// note about an earlier start is over too.
	_, err = tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'working', result = '' WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND agent_id = $4 AND state IN ('blocked', 'working')",
		a.RunID, a.StepID, a.Attempt, agentID)
	return err
}

// Asked is what an agent asked for: a test run or an action run. The proof that a test can fail belongs to the
// test run that it checks.
type Asked struct {
	// Resource is ResourceTest or ResourceAction, and Holder the identifier of the test run or the action run.
	Resource, Holder string
	// Sent is true when a machine has any of the work.
	Sent bool
}

// Ask stores the run, the attempt and the profile with which an agent asks for a test run or an action run. The
// work has its authority from there, also when the agent has another run before the work ends. The work of an
// agent without a run gets no run, and no rule of a run reaches it.
func (s *Service) Ask(ctx context.Context, tx *store.Tx, resource, holder, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil {
		return err
	}
	step, attempt := "", 0
	if a != nil && a.RunID != "" {
		if step, attempt, err = a.workedFor(ctx, tx); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_work (resource, holder, run_id, step_id, attempt, profile_id, profile_scope, profile_repository_id, profile_version)
SELECT $1, $2, v.run_id, $4, $5, coalesce(v.profile_id, ''), coalesce(v.profile_scope, ''), coalesce(v.profile_repository_id, ''), coalesce(v.profile_version, 0)
FROM (SELECT 1) AS one LEFT JOIN workflow_assignments v ON v.agent_id = $3`,
		resource, holder, agentID, step, attempt)
	return err
}

// AskAgain gives a repetition of earlier work the authority of that work.
func (s *Service) AskAgain(ctx context.Context, tx *store.Tx, resource, holder, earlier string) error {
	_, err := tx.Exec(ctx, `INSERT INTO workflow_work (resource, holder, run_id, step_id, attempt, profile_id, profile_scope, profile_repository_id, profile_version)
SELECT resource, $2, run_id, step_id, attempt, profile_id, profile_scope, profile_repository_id, profile_version FROM workflow_work WHERE resource = $1 AND holder = $3`,
		resource, holder, earlier)
	return err
}

// readAsked returns the assignment with which the agent asked for the work, or nil. It has no more than the
// authority of the work needs.
func readAsked(ctx context.Context, q Querier, w Asked) (*Assignment, error) {
	a := &Assignment{}
	var revoked string
	var lost bool
	err := q.QueryRow(ctx, `SELECT coalesce(w.run_id, ''), w.step_id, w.attempt, w.lost, coalesce(d.name, '') FROM workflow_work w
LEFT JOIN definitions d ON d.kind = 'agent' AND d.scope = w.profile_scope AND d.repository_id = w.profile_repository_id AND d.id = w.profile_id
    AND d.version = w.profile_version AND d.state = 'revoked'
WHERE w.resource = $1 AND w.holder = $2`, w.Resource, w.Holder).Scan(&a.RunID, &a.StepID, &a.Attempt, &lost, &revoked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case lost:
		a.revoked = "Studio was updated, and nothing says for which run the agent asked for it."
		return a, nil
	case a.RunID == "":
		return nil, nil
	}
	var found bool
	if a.run, found, err = readRun(ctx, q, a.RunID); err != nil || !found {
		return nil, err
	}
	if a.revoked = a.run.revoked; a.revoked == "" && revoked != "" {
		a.revoked = "The owner revoked this version of the profile " + revoked + "."
	}
	return a, nil
}

// lockAsked locks the tree of the run that the work belongs to, and returns that run. It is empty for work
// without one.
func lockAsked(ctx context.Context, tx *store.Tx, w Asked) (runID string, err error) {
	err = tx.QueryRow(ctx, "SELECT coalesce(run_id, '') FROM workflow_work WHERE resource = $1 AND holder = $2", w.Resource, w.Holder).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil || runID == "" {
		return "", err
	}
	return runID, lockRun(ctx, tx, runID)
}

// Work is a part of what an agent asked for that is about to go to a machine.
type Work struct {
	// Resource is one of the kinds of limits, and Holder the identifier of the test run, the action run or
	// the test job.
	Resource, Holder string
	Asked            Asked
}

// RoomForWork locks the run in which an agent asked for work and returns why the work does not fit now, or an
// empty text. Work that holds a place already fits. The caller asks StillUseless first, and calls HoldWork in
// the same write when it sends the work. Work of an agent without a run has no limit.
func (s *Service) RoomForWork(ctx context.Context, tx *store.Tx, w Work) (string, error) {
	runID, err := lockAsked(ctx, tx, w.Asked)
	if err != nil || runID == "" {
		return "", err
	}
	if err := s.release(ctx, tx, runID); err != nil {
		return "", err
	}
	var holds bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workflow_reservations WHERE resource = $1 AND holder = $2 AND released_at IS NULL)", w.Resource, w.Holder).Scan(&holds); err != nil || holds {
		return "", err
	}
	var full Full
	for _, kind := range workLimits {
		if kind.resource == w.Resource {
			full, err = s.full(ctx, tx, runID, w.Resource, "", kind.one, kind.all)
		}
	}
	return full.Reason, err
}

// Useless returns why work that an agent asked for in a run has no use any more, or an empty text. Work of a
// run that was stopped ends, and so does work of a run that lost a definition of its own or of a run above
// to a revocation. That holds also when a machine has the work, which keeps its place until it has ended.
// Work of an attempt that was refused or replaced ends only while no machine has any of it. Work of an
// accepted step goes on, because its result belongs to the project. A later run of the same agent changes
// nothing.
func Useless(ctx context.Context, q Querier, w Asked) (string, error) {
	a, err := readAsked(ctx, q, w)
	if err != nil || a == nil {
		return "", err
	}
	if a.revoked != "" {
		return a.revoked, nil
	}
	lost, err := a.lostAbove(ctx, q)
	switch {
	case err != nil || lost != "":
		return lost, err
	case a.run.state == "stopped":
		return "The run of the agent that asked for it was stopped.", nil
	case w.Sent:
		return "", nil
	}
	replaced, err := a.replaced(ctx, q)
	if err != nil || !replaced {
		return "", err
	}
	return "The step of the agent that asked for it was refused or began again.", nil
}

// StillUseless is Useless in the write that sends the work. It locks the run of the work, so the answer holds
// until the end of that write. Everything that a server sends for an agent asks it, whatever counts it.
func (s *Service) StillUseless(ctx context.Context, tx *store.Tx, w Asked) (string, error) {
	if _, err := lockAsked(ctx, tx, w); err != nil {
		return "", err
	}
	return Useless(ctx, tx, w)
}

// lostAbove returns why the agent's run lost what it had from the profiles of the runs above it, or an empty
// text. The work of a run can outlast the run, so it reads the versions that the runs above keep, whatever
// their state is. A run that began after a revocation has nothing from that version.
func (a *Assignment) lostAbove(ctx context.Context, q Querier) (string, error) {
	var version int
	var name string
	err := q.QueryRow(ctx, `WITH RECURSIVE line (id) AS (
    SELECT parent_run_id FROM workflow_runs WHERE id = $1
    UNION ALL SELECT r.parent_run_id FROM line JOIN workflow_runs r ON r.id = line.id)
SELECT d.version, d.name FROM line JOIN workflow_run_agents p ON p.run_id = line.id
JOIN definitions d ON d.kind = 'agent' AND d.scope = p.profile_scope AND d.repository_id = p.profile_repository_id AND d.id = p.profile_id AND d.version = p.profile_version
WHERE d.state = 'revoked' AND d.revoked_at > $2 ORDER BY d.revoked_at LIMIT 1`, a.RunID, a.run.startedAt).Scan(&version, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "The owner revoked version " + strconv.Itoa(version) + " of the profile " + name + ", and the run of the agent that asked for it relied on it.", nil
}

// replaced reports whether the attempt of an assignment counts for nothing any more, in its own run or in a run
// above. The assignment names the step that the agent works for.
func (a *Assignment) replaced(ctx context.Context, q Querier) (bool, error) {
	for run, step, number := a.RunID, a.StepID, a.Attempt; ; {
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

// HoldWork stores that the work holds a place of the run in which an agent asked for it.
func (s *Service) HoldWork(ctx context.Context, tx *store.Tx, w Work) error {
	runID, err := lockAsked(ctx, tx, w.Asked)
	if err != nil || runID == "" {
		return err
	}
	return s.take(ctx, tx, runID, w.Resource, "", w.Holder)
}
