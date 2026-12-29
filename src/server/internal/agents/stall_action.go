package agents

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Each piece of work on a stall notice names its cause and the one action of a person that can help now.
// The sweep keeps both current, and ActOnStall reads them again before it carries the action out.

// stallState is what the notice says about a piece of work.
type stallState struct {
	Cause              webv1.StalledWorkCause
	Action             webv1.StalledWorkAction
	Agent, ActionAgent string
	// Revision names the assignment of the work and the starts of both agents.
	Revision string
	// Way says in a full sentence what brings the work back.
	Way string
}

// stallPlace is where a stalled piece of work belongs.
type stallPlace struct {
	Kind, ProjectLead, Team, Worker, Task, Sprint, Title string
	TaskKind                                             int32
	// Assignment counts the assignments of a task or the submissions of a sprint.
	Assignment int64
}

func (p stallPlace) review() bool {
	return p.Kind == "review" || p.TaskKind == int32(webv1.TaskKind_TASK_KIND_REVIEW)
}

// lead is the agent that brings the work back: the team lead of its sprint, or the project lead, who alone
// starts the reviewer of a deliverable of an import.
func (p stallPlace) lead() string {
	switch {
	case p.Kind == "lead" || p.Kind == "import":
		return p.Worker
	case p.Kind == "review" || p.Team == "":
		return p.ProjectLead
	}
	return p.Team
}

func readStallPlace(ctx context.Context, q machines.Querier, key string) (stallPlace, error) {
	kind, id, _ := strings.Cut(key, "/")
	p := stallPlace{Kind: kind}
	err := q.QueryRow(ctx, `
SELECT p.lead_agent_id, coalesce(tm.id, ''), coalesce(CASE
    WHEN $1 = 'task' THEN t.holder_agent_id
    WHEN $1 = 'review' THEN (SELECT r.worker_id FROM import_reviews r WHERE r.sprint_id = s.id
        AND r.submission = (SELECT max(o.number) FROM sprint_outputs o WHERE o.sprint_id = s.id AND o.phase_id = 'collect'))
    WHEN $1 = 'lead' THEN CASE WHEN s.phase_id = 'queued' THEN p.lead_agent_id ELSE coalesce(tm.id, p.lead_agent_id) END
    ELSE a.id END, ''), coalesce(t.id, ''), coalesce(s.id, ''), coalesce(t.title, s.name, p.name), coalesce(t.kind, 0),
    CASE $1 WHEN 'task' THEN (SELECT coalesce(max(e.number), 0) FROM task_events e WHERE e.task_id = t.id AND e.kind IN (3, 4, 8))
        WHEN 'review' THEN (SELECT coalesce(max(o.number), 0) FROM sprint_outputs o WHERE o.sprint_id = s.id AND o.phase_id = 'collect') ELSE 0 END
FROM projects p LEFT JOIN tasks t ON $1 = 'task' AND t.id = $2
LEFT JOIN sprints s ON s.id = CASE WHEN $1 IN ('lead', 'review') THEN $2 ELSE t.sprint_id END
LEFT JOIN teams tm ON NOT tm.deleted AND s.id = ANY(tm.sprint_ids)
LEFT JOIN agents a ON $1 IN ('import', 'start') AND a.id = $2
WHERE p.id = coalesce(t.project_id, s.project_id, a.project_id)`, kind, id).Scan(&p.ProjectLead, &p.Team, &p.Worker, &p.Task, &p.Sprint, &p.Title, &p.TaskKind, &p.Assignment)
	return p, err
}

// stallAgent is what an action needs to know of an agent.
type stallAgent struct {
	State, Machine string
	Holds, Silent  bool
}

func readStallAgent(ctx context.Context, q machines.Querier, id string, now time.Time) (a stallAgent, err error) {
	err = q.QueryRow(ctx, "SELECT a.state, a.machine_id, a.holds_folder, "+silentTurn("a")+" FROM agents a WHERE a.id = $2", now, id).Scan(&a.State, &a.Machine, &a.Holds, &a.Silent)
	return a, err
}

func (a stallAgent) ended() bool { return a.State == "failed" || a.State == "stopped" }

func (a stallAgent) cause(lead bool) webv1.StalledWorkCause {
	switch {
	case a.State == "failed" && a.Holds:
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_HOLDS_FOLDER
	case a.State == "failed":
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_ERRORED
	case a.State == "stopped":
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_STOPPED
	case a.Silent:
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_SILENT
	case a.State == "idle" && lead:
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_LEAD_IDLE
	case a.State == "idle":
		return webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_NO_RESULT
	}
	return webv1.StalledWorkCause_STALLED_WORK_CAUSE_OTHER
}

// stallStateOf reads why the work of a key stands still, and what helps.
func (s *Service) stallStateOf(ctx context.Context, q machines.Querier, key string, now time.Time) (stallState, stallPlace, error) {
	st, place, err := s.readStallState(ctx, q, key, now)
	if err != nil {
		return st, place, err
	}
	refused, err := s.needSignIn(ctx, q, &st, place)
	if err != nil {
		return st, place, err
	}
	var start, actionStart string
	err = q.QueryRow(ctx, "SELECT coalesce((SELECT start_id FROM agents WHERE id = $1), ''), coalesce((SELECT start_id FROM agents WHERE id = $2), '')", st.Agent, st.ActionAgent).Scan(&start, &actionStart)
	st.Revision = fmt.Sprintf("%d/%s/%s/%s/%s", place.Assignment, st.Agent, start, st.ActionAgent, actionStart)
	if err != nil || place.ProjectLead == "" {
		return st, place, err
	}
	about, end := place.ProjectLead, " and the work again."
	if place.Kind == "start" {
		about, end = place.Worker, " again."
	}
	var name, state string
	if err := q.QueryRow(ctx, "SELECT name, state FROM agents WHERE id = $1", about).Scan(&name, &state); err != nil {
		return st, place, err
	}
	switch {
	case refused != "":
		st.Way = refused + " A new sign-in lets the work go on."
	case place.Kind == "start" || state == "failed" || state == "stopped":
		st.Way = "Resume starts " + name + end
	default:
		st.Way = "A message to " + name + " starts the work again."
	}
	return st, place, nil
}

// needSignIn returns why the harness of an agent that should go on has no working sign-in. A message cannot help
// such an agent, so the action goes.
func (s *Service) needSignIn(ctx context.Context, q machines.Querier, st *stallState, place stallPlace) (refused string, err error) {
	if place.ProjectLead == "" || st.Action == webv1.StalledWorkAction_STALLED_WORK_ACTION_RESUME_AGENT || st.Cause == webv1.StalledWorkCause_STALLED_WORK_CAUSE_AGENT_HOLDS_FOLDER {
		return "", nil
	}
	needed := []string{st.Agent, st.ActionAgent}
	if st.Action == webv1.StalledWorkAction_STALLED_WORK_ACTION_NONE {
		needed = append(needed, place.lead())
	}
	for _, id := range needed {
		if id == "" {
			continue
		}
		var machine, harness, signIn string
		if err := q.QueryRow(ctx, "SELECT machine_id, harness, coalesce(sign_in_id, '') FROM agents WHERE id = $1", id).Scan(&machine, &harness, &signIn); err != nil {
			return "", err
		}
		standing, err := s.startStanding(ctx, q, machine, harness, signIn)
		if err != nil {
			return "", err
		}
		if standing.Refused != "" && id == st.ActionAgent {
			st.Action, st.ActionAgent = webv1.StalledWorkAction_STALLED_WORK_ACTION_NONE, ""
		}
		refused = cmp.Or(refused, standing.Refused)
	}
	if refused != "" {
		st.Cause = webv1.StalledWorkCause_STALLED_WORK_CAUSE_OTHER
	}
	return refused, nil
}

func (s *Service) readStallState(ctx context.Context, q machines.Querier, key string, now time.Time) (stallState, stallPlace, error) {
	st := stallState{Cause: webv1.StalledWorkCause_STALLED_WORK_CAUSE_OTHER, Action: webv1.StalledWorkAction_STALLED_WORK_ACTION_NONE}
	place, err := readStallPlace(ctx, q, key)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		return st, place, err
	}
	var worker stallAgent
	if place.Worker != "" {
		if worker, err = readStallAgent(ctx, q, place.Worker, now); err != nil {
			return st, place, err
		}
		st.Agent, st.Cause = place.Worker, worker.cause(place.Kind == "lead" || place.Kind == "import")
		if worker.ended() && worker.Holds {
			// Nobody takes the work over while the folder is held.
			return st, place, nil
		}
	} else if place.review() {
		st.Cause = webv1.StalledWorkCause_STALLED_WORK_CAUSE_NO_REVIEWER
	}
	resume := func(id string) (bool, error) {
		ok, err := s.canResumeNow(ctx, q, id)
		if ok {
			st.Action, st.ActionAgent = webv1.StalledWorkAction_STALLED_WORK_ACTION_RESUME_AGENT, id
		}
		return ok, err
	}
	if place.Kind == "start" || place.Kind == "task" && worker.State == "failed" {
		if done, err := resume(place.Worker); err != nil || done || place.Kind == "start" {
			return st, place, err
		}
	}
	for _, id := range []string{place.lead(), place.ProjectLead} {
		lead, err := readStallAgent(ctx, q, id, now)
		if err != nil {
			return st, place, err
		}
		if lead.ended() {
			if done, err := resume(id); err != nil || done {
				return st, place, err
			}
			continue
		}
		if away, err := s.notConnected(ctx, q, []string{lead.Machine}); err != nil {
			return st, place, err
		} else if len(away) > 0 {
			continue
		}
		switch {
		case id == place.lead() && id != place.Worker && (place.Worker == "" || worker.ended()):
			st.Action = webv1.StalledWorkAction_STALLED_WORK_ACTION_START_AGENT
			if place.review() {
				st.Action = webv1.StalledWorkAction_STALLED_WORK_ACTION_START_REVIEWER
			}
		case lead.State == "idle":
			st.Action, st.ActionAgent = webv1.StalledWorkAction_STALLED_WORK_ACTION_WAKE_LEAD, id
		}
		return st, place, nil
	}
	return st, place, nil
}

// canResumeNow follows the rule of can_resume, and also needs the machine's connection.
func (s *Service) canResumeNow(ctx context.Context, q machines.Querier, id string) (bool, error) {
	agent, err := scanAgentCollectionRecord(q.QueryRow(ctx, agentCollectionSelect+" WHERE a.id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.loadCanResume(ctx, q, agent); err != nil || !agent.CanResume {
		return false, err
	}
	away, err := s.notConnected(ctx, q, []string{agent.RunnerId})
	return err == nil && len(away) == 0, err
}

// saveStallState writes the state of a piece of work on its notice.
func saveStallState(ctx context.Context, tx *store.Tx, key string, st stallState) error {
	var project string
	err := tx.QueryRow(ctx, `
UPDATE stalled_work SET cause = $2, action = $3, agent_id = NULLIF($4, ''), action_agent_id = NULLIF($5, ''), revision = $6, way = $7
WHERE work_key = $1 RETURNING project_id`, key, int32(st.Cause), int32(st.Action), st.Agent, st.ActionAgent, st.Revision, st.Way).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

func stallRefusal(sentence string) error {
	return &WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: sentence}
}

const (
	stallMoved  = "The work moved in the meantime."
	stallNoStep = "Nothing can start this work now."
)

var (
	// errStallAsks rolls a try back, because its start needs an answer of a machine first.
	errStallAsks    = store.NewDomainError("The start asks a machine first.")
	errStallProject = store.NewDomainError("The project was not found.")
)

// ActOnStall carries out the action that a person chose for a piece of work of a stall notice, for the lead
// of the work. It is one keyed write.
func (s *Service) ActOnStall(ctx context.Context, receipt store.Request, req *webv1.ActOnStalledWorkRequest) (*webv1.ActOnStalledWorkResponse, error) {
	asking, questions := link.WithQuestions(ctx)
	for {
		var refusal error
		reply, err := s.store.WriteOnce(asking, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			waits, err := s.actOnStall(ctx, tx, req)
			if questions.Open() {
				return nil, errStallAsks
			}
			if err != nil {
				refusal = publicRefusal(err)
				return nil, err
			}
			done := new(webv1.ActOnStalledWorkResponse)
			if waits != "" {
				done.WaitsBecause = &waits
			}
			return proto.Marshal(done)
		})
		switch {
		case errors.Is(err, errStallAsks):
			// A question that comes up only in the second run stays without an answer.
			questions.Answer(ctx)
			continue
		case refusal != nil:
			return nil, refusal
		case errors.Is(err, errStallProject):
			return nil, connect.NewError(connect.CodeNotFound, errStallProject)
		case err != nil:
			return nil, resumeWriteError(err)
		}
		response := new(webv1.ActOnStalledWorkResponse)
		if err := proto.Unmarshal(reply, response); err != nil {
			return nil, agentActionWriteError(errActionInternal)
		}
		return response, nil
	}
}

func (s *Service) actOnStall(ctx context.Context, tx *store.Tx, req *webv1.ActOnStalledWorkRequest) (waits string, err error) {
	now, key := time.Now(), req.GetWorkId()
	read := func() (stallState, stallPlace, error) {
		var project, listed bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND NOT deleted), EXISTS (SELECT 1 FROM project_stalls n JOIN stalled_work w ON w.project_id = n.project_id
    WHERE n.project_id = $1 AND n.id = $2 AND w.work_key = $3 AND `+recovered+`)`,
			req.GetProjectId(), req.GetStallId(), key).Scan(&project, &listed); err != nil {
			return stallState{}, stallPlace{}, err
		}
		if !project {
			return stallState{}, stallPlace{}, errStallProject
		}
		if !listed {
			return stallState{}, stallPlace{}, stallRefusal(stallMoved)
		}
		st, place, err := s.stallStateOf(ctx, tx, key, now)
		if err == nil && (st.Action != req.GetAction() || st.Revision != req.GetRevision()) {
			err = stallRefusal(stallMoved)
		}
		return st, place, err
	}
	st, place, err := read()
	if err != nil {
		return "", err
	}
	target := st.ActionAgent
	switch st.Action {
	case webv1.StalledWorkAction_STALLED_WORK_ACTION_START_REVIEWER, webv1.StalledWorkAction_STALLED_WORK_ACTION_START_AGENT:
		target = place.lead()
	case webv1.StalledWorkAction_STALLED_WORK_ACTION_WAKE_LEAD, webv1.StalledWorkAction_STALLED_WORK_ACTION_RESUME_AGENT:
	default:
		return "", stallRefusal(stallNoStep)
	}
	var machine string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", target).Scan(&machine); err != nil {
		return "", err
	}
	if _, err := s.registry.Lock(ctx, tx, machine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return "", err
	}
	// Under the lock, the action of another person or a movement of the work shows.
	if again, _, err := read(); err != nil {
		return "", err
	} else if again != st {
		return "", stallRefusal(stallMoved)
	}
	// A notice can be older than a pause, a stop, a wait or the end of the work.
	work := stalledWork{Kind: place.Kind, Sprint: place.Sprint, Task: place.Task, Worker: place.Worker, ProjectLead: place.ProjectLead}
	for _, waits := range []func() (bool, error){
		func() (bool, error) { open, err := stallOpen(ctx, tx, key); return !open, err },
		func() (bool, error) { return s.waitsOnPurpose(ctx, tx, work, now) },
		func() (bool, error) { return s.waitsForPlace(ctx, tx, work, now) },
		func() (bool, error) { return s.recoveryWait(ctx, tx, work, now) },
	} {
		if moved, err := waits(); err != nil {
			return "", err
		} else if moved {
			return "", stallRefusal(stallMoved)
		}
	}
	switch st.Action {
	case webv1.StalledWorkAction_STALLED_WORK_ACTION_WAKE_LEAD:
		err = s.wakeForStall(ctx, tx, target, machine, place)
	case webv1.StalledWorkAction_STALLED_WORK_ACTION_RESUME_AGENT:
		if _, err = s.resumeAgent(ctx, tx, target, ""); err != nil {
			err = s.explainResume(ctx, tx, target, err)
		}
	default:
		waits, err = s.startForStall(ctx, tx, target, machine, place)
	}
	if err != nil {
		return "", err
	}
	// A stall after the person's action is a new one.
	if _, err := tx.Exec(ctx, "DELETE FROM work_recovery_budgets WHERE work_id = $1", key); err != nil {
		return "", err
	}
	return waits, s.withdrawRecovery(ctx, tx, key)
}

// wakeForStall tells an idle lead to take the work up, with what the sweep would tell it.
func (s *Service) wakeForStall(ctx context.Context, tx *store.Tx, lead, machine string, place stallPlace) error {
	var text, more string
	var err error
	switch {
	case place.Kind == "import":
		text = "The project " + place.Title + " is unfinished."
		more, err = importLeft(ctx, tx, lead)
	case place.Kind == "review":
		text = "The review of sprint " + place.Title + " (" + place.Sprint + ") is stalled."
		more, err = board.StalledVerification(ctx, tx, place.Sprint)
	case place.Task != "":
		text = "Task " + place.Title + " (" + place.Task + ") is stalled."
	default:
		text = "Sprint " + place.Title + " (" + place.Sprint + ") is stalled."
	}
	if err != nil {
		return err
	}
	return s.SendNotice(ctx, tx, machine, lead, lead, "The owner asks you to continue this work. "+text+more)
}

// startForStall starts the agent that the work lacks, by the rules of the lead's own start_worker.
func (s *Service) startForStall(ctx context.Context, tx *store.Tx, lead, machine string, place stallPlace) (string, error) {
	if s.StartForLead == nil {
		return "", stallRefusal(stallNoStep)
	}
	request := &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER}
	switch {
	case place.Task != "":
		request.TaskId = &place.Task
		switch webv1.TaskKind(place.TaskKind) {
		case webv1.TaskKind_TASK_KIND_REVIEW:
		case webv1.TaskKind_TASK_KIND_TESTS:
			request.Role = linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER
		default:
			request.Role = linkv1.WorkerRole_WORKER_ROLE_BUILDER
		}
	default:
		// The review of a deliverable is as large as its largest task.
		request.ReviewedSubjectId = place.Team
		request.ComplexityReason = "The largest task of the deliverable has this size."
		var size, area int32
		err := tx.QueryRow(ctx, "SELECT complexity, work_area FROM tasks WHERE sprint_id = $1 AND state <> 'dropped' ORDER BY complexity DESC, number LIMIT 1", place.Sprint).Scan(&size, &area)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		request.Complexity, request.WorkArea = linkv1.WorkerComplexity(size), webv1.ModelWorkArea(area)
	}
	return s.StartForLead(ctx, tx, machine, lead, request)
}
