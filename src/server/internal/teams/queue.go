package teams

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// queueInterval is how often the server looks for a free place for the starts that wait.
const queueInterval = 3 * time.Second

// FirstStartFunc launches the lead of a project whose first start waited, in the caller's write.
type FirstStartFunc func(ctx context.Context, tx *store.Tx, w workflow.QueuedStart) error

// SetFirstStart installs the launch of a project's first agent. Call it once, before the server serves.
func (p *Part) SetFirstStart(launch FirstStartFunc) { p.firstStart = launch }

// SetWorkflows installs the Workflow part, which holds the assignments, the steps and the queue of
// starts. Call it once, before the server serves.
func (p *Part) SetWorkflows(service *workflow.Service) { p.workflows = service }

type queuedStartKey struct{}

// fromQueue reports whether a start waited in the queue before this try.
func fromQueue(ctx context.Context) bool { return ctx.Value(queuedStartKey{}) != nil }

// placeStart returns the start with the place and the kind of work that the caller's assignment
// allows. The role that the request names only selects a place.
func (p *Part) placeStart(ctx context.Context, tx *store.Tx, callerID string, request *linkv1.StartWorkerRequest) (*workflow.Assignment, *linkv1.StartWorkerRequest, error) {
	if p.workflows == nil {
		return nil, request, nil
	}
	caller, err := workflow.ReadAssignment(ctx, tx, callerID)
	if err != nil {
		return nil, nil, err
	}
	place, err := caller.StartPlace(ctx, tx, request.GetAgent(), agentRole(request.GetRole()), request.GetTaskId() != "")
	if err != nil {
		return nil, nil, err
	}
	request = proto.CloneOf(request)
	request.Agent = place.ID
	request.Role = workerRole(place.Kind)
	return caller, request, nil
}

// startWork names what a start is for and who asked. Two starts that an agent asks for with the same work
// are one waiting start. Those of two agents wait apart, so the end of one agent leaves the start of the other.
func startWork(asker string, r *linkv1.StartWorkerRequest) string {
	switch {
	case r.GetTaskId() != "":
		return "task:" + r.GetTaskId() + ":" + asker
	case r.GetSprintId() != "":
		return "sprint:" + r.GetSprintId() + ":" + asker
	}
	sum := sha256.Sum256([]byte(asker + "\x00" + r.GetAgent() + "\x00" + r.GetDiscoveryPart() + "\x00" + r.GetReviewedSubjectId() + "\x00" + r.GetTask()))
	return "text:" + hex.EncodeToString(sum[:])
}

// waitTurn refuses a direct start while an older start of the same place waits, so that starts begin
// in the order they were asked for.
func (p *Part) waitTurn(ctx context.Context, tx *store.Tx, caller *workflow.Assignment, request *linkv1.StartWorkerRequest) error {
	if caller == nil || fromQueue(ctx) {
		return nil
	}
	waiting, err := workflow.Waiting(ctx, tx, caller.RunID)
	if err != nil {
		return err
	}
	for _, w := range waiting {
		if w.Work == startWork(caller.AgentID, request) {
			return nil
		}
		if w.Place == request.GetAgent() {
			return &agents.NoPlace{RunID: caller.RunID, Agent: w.Place, Reason: w.Reason}
		}
	}
	return nil
}

// queueStart stores a start that found no place, and answers the lead with the reason.
func (p *Part) queueStart(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest, full *agents.NoPlace) (*linkv1.CallToolResponse, error) {
	_, request, err := p.placeStart(ctx, tx, req.GetAgentId(), req.GetStartWorker())
	if err != nil {
		return nil, err
	}
	kept, err := proto.Marshal(req)
	if err != nil {
		return nil, err
	}
	id, reason, err := p.workflows.Enqueue(ctx, tx, workflow.QueuedStart{RunID: full.RunID, MachineID: machineID, LeadID: req.GetAgentId(),
		Place: full.Agent, Work: startWork(req.GetAgentId(), request), Request: kept, Reason: full.Reason})
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
		State: "waiting", QueuedStartId: id, QueuedReason: reason,
	}}}, nil
}

// RunQueue starts the agents that wait for a place, until the context ends. The queue is stored, so
// a restart of the server continues it.
func (p *Part) RunQueue(ctx context.Context, db *store.Store, service *agents.Service, report func(error), passes <-chan chan error) {
	ticker := time.NewTicker(queueInterval)
	defer ticker.Stop()
	var reply chan error
	for {
		err := p.TryQueue(ctx, db, service)
		if reply != nil {
			reply <- err
			reply = nil
		} else if err != nil && ctx.Err() == nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case reply = <-passes:
		}
	}
}

// TryQueue tries each waiting start once, oldest first. Before that it stops the agents of steps that
// are over and the agents under a revoked version, and gives back the places of agents that ended.
func (p *Part) TryQueue(ctx context.Context, db *store.Store, service *agents.Service) error {
	type reviewWait struct{ Project, Lead, Machine string }
	var reviews, repairs []reviewWait
	var waiting []workflow.QueuedStart
	var finished, revoked []string
	if err := p.workflows.Release(ctx); err != nil {
		return err
	}
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if finished, err = workflow.Finished(ctx, tx, "", "", ""); err != nil {
			return err
		}
		if revoked, err = workflow.RevokedAgents(ctx, tx); err != nil {
			return err
		}
		if work := p.work(); work != nil && work.ImportReviewReply != nil {
			rows, err := tx.Query(ctx, `SELECT p.id,p.lead_agent_id,p.machine_id FROM import_candidate_reviews c
 JOIN projects p ON p.id=c.project_id JOIN agents a ON a.id=p.lead_agent_id
 WHERE c.last_wait=$1 AND c.verdict='' AND c.problem='' AND a.state='idle' AND p.import_status=1
 AND NOT p.archived AND NOT p.deleted AND NOT p.import_end_requested ORDER BY p.id`, board.ImportReviewCapacityWait)
			if err != nil {
				return err
			}
			reviews, err = pgx.CollectRows(rows, pgx.RowToStructByPos[reviewWait])
			if err != nil {
				return err
			}
		}
		if p.ContinueImportRepairs != nil {
			rows, err := tx.Query(ctx, `SELECT DISTINCT p.id,p.lead_agent_id,p.machine_id FROM projects p
 JOIN import_candidate_reviews c ON c.project_id=p.id JOIN import_repair_workers f ON f.project_id=p.id AND f.manifest=c.manifest
 LEFT JOIN agents a ON a.id=f.worker_id
 WHERE p.import_status=1 AND NOT p.archived AND NOT p.deleted AND NOT p.import_end_requested
 AND NOT f.handed_off AND c.problem<>'' AND c.verdict='' AND (
   f.answer IS NULL AND (f.worker_id='' OR (a.state IN ('failed','stopped') OR a.state='idle' AND a.active_turn IS NULL AND a.last_turn>0) AND a.resume_mark IS NULL)
   OR NOT EXISTS(SELECT 1 FROM import_repair_workers g WHERE g.project_id=f.project_id AND g.manifest=f.manifest AND (g.answer IS NULL OR g.stopped)))
 ORDER BY p.id`)
			if err != nil {
				return err
			}
			repairs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[reviewWait])
			if err != nil {
				return err
			}
		}
		waiting, err = workflow.Waiting(ctx, tx, "")
		return err
	}); err != nil {
		return err
	}
	var failed error
	for _, id := range finished {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := service.StopFinished(ctx, tx, id, "")
			return err
		}); err != nil {
			failed = err
		}
	}
	for _, id := range revoked {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return service.StopRevokedAgent(ctx, tx, id) }); err != nil {
			failed = err
		}
	}
	round := queueRound{part: p, db: db, service: service, full: map[string]string{}, closed: map[string]string{}}
	// A start that asks a machine keeps its place, and so do the younger ones behind it, whose own questions
	// are asked with it. The starts of the other places do not wait for the answers.
	var asking []askingStart
	behind := map[string]bool{}
	for _, w := range waiting {
		_, _, isStep := w.StepOf()
		ctx, questions := link.WithQuestions(ctx)
		switch err := round.try(ctx, w, questions, !isStep && behind[placeOf(w)]); {
		case errors.Is(err, errQueueAsks):
			asking = append(asking, askingStart{w, questions})
			behind[placeOf(w)] = true
		case err != nil:
			failed = err
		}
	}
	var answers sync.WaitGroup
	for _, a := range asking {
		answers.Go(func() { a.questions.Answer(ctx) })
	}
	answers.Wait()
	for _, a := range asking {
		// A question that comes up only now is asked in the next round.
		if err := round.try(a.questions.In(ctx), a.start, a.questions, false); err != nil {
			failed = err
		}
	}
	// Candidate reviewers have assignments frozen by the runner. When
	// capacity returns, recheck the import before starting any of them.
	for _, r := range reviews {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if reason, err := service.LockForStart(ctx, tx, r.Machine); err != nil || reason != "" {
				return err
			}
			var waiting bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_candidate_reviews c JOIN projects p ON p.id=c.project_id
 WHERE c.project_id=$1 AND p.lead_agent_id=$2 AND p.machine_id=$3 AND c.last_wait=$4 AND c.verdict='' AND c.problem='' AND NOT p.import_end_requested)`, r.Project, r.Lead, r.Machine, board.ImportReviewCapacityWait).Scan(&waiting); err != nil || !waiting {
				return err
			}
			if room, err := service.ReviewerRoom(ctx, tx, r.Project, r.Machine); err != nil || !room {
				return err
			}
			return p.work().ContinueImport(ctx, tx, r.Lead)
		}); err != nil {
			failed = err
		}
	}
	for _, r := range repairs {
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if reason, err := service.LockForStart(ctx, tx, r.Machine); err != nil || reason != "" {
				return err
			}
			return p.ContinueImportRepairs(ctx, tx, r.Project, r.Machine)
		}); err != nil {
			failed = err
		}
	}
	return failed
}

// askingStart is a waiting start that is tried again after the machines answered its questions.
type askingStart struct {
	start     workflow.QueuedStart
	questions *link.Questions
}

// errQueueAsks rolls a try back, because it needs an answer of a machine first.
var errQueueAsks = store.NewDomainError("the waiting start asks a machine first")

func placeOf(w workflow.QueuedStart) string { return w.RunID + "\x00" + w.Place }

// queueRound tries the waiting starts once. After one start of a place found no room, the younger ones of
// that place keep their order. The start of a step has none, because each one can go to another machine. A
// machine that takes no start now holds back its own starts and those of no other machine.
type queueRound struct {
	part         *Part
	db           *store.Store
	service      *agents.Service
	full, closed map[string]string
}

// try starts one waiting agent if its rules allow it. With onlyAsk it changes nothing and only learns what the
// start has to ask.
func (r queueRound) try(ctx context.Context, w workflow.QueuedStart, questions *link.Questions, onlyAsk bool) error {
	p, key := r.part, placeOf(w)
	reason := r.closed[w.MachineID]
	_, _, isStep := w.StepOf()
	if !isStep {
		reason = cmp.Or(reason, r.full[key])
	}
	if reason != "" && reason == w.Reason {
		return nil
	}
	known := reason != ""
	var away, alone bool
	if err := r.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if reason != "" {
			return p.workflows.KeepWaiting(ctx, tx, w, reason)
		}
		var err error
		if reason, err = r.service.LockForStart(ctx, tx, w.MachineID); err != nil {
			return err
		}
		if away = reason != ""; away {
			return p.workflows.KeepWaiting(ctx, tx, w, reason)
		}
		reason, alone, err = p.tryStart(ctx, tx, r.service, w)
		if onlyAsk || questions.Open() {
			return errQueueAsks
		}
		return err
	}); err != nil {
		return err
	}
	switch {
	case known || reason == "":
	case away:
		r.closed[w.MachineID] = reason
	case !alone && !isStep:
		r.full[key] = reason
	}
	return nil
}

// tryStart starts one waiting agent in the caller's write, which holds the lock of the machine. It
// returns the reason when there is still no place, and alone when that reason holds back no other start. A
// start that the rules no longer allow ends, and its lead hears why.
func (p *Part) tryStart(ctx context.Context, tx *store.Tx, service *agents.Service, w workflow.QueuedStart) (reason string, alone bool, err error) {
	still, err := workflow.StillWaiting(ctx, tx, &w)
	if err != nil || !still {
		return "", false, err
	}
	// Keep every request in order, including workers and workflow steps. Recheck
	// the caller's authority only when the pause ends.
	if paused, err := projects.LeadPaused(ctx, tx, w.LeadID); err != nil {
		return "", false, err
	} else if paused {
		reason := projects.ErrPaused.Error()
		return reason, true, p.workflows.KeepWaiting(ctx, tx, w, reason)
	}
	var agentID, name string
	err = tx.Savepoint(ctx, func(child *store.Tx) error {
		var err error
		agentID, name, err = p.startWaiting(context.WithValue(ctx, queuedStartKey{}, w.ID), child, service, w)
		return err
	})
	var full *agents.NoPlace
	switch {
	case errors.As(err, &full):
		reason := full.Reason
		if full.Full.Reason != "" {
			if reason, err = service.MakeRoom(ctx, tx, w.RunID, w.MachineID, full.Full); err != nil {
				return "", false, err
			}
		}
		return reason, full.Alone, p.workflows.KeepWaiting(ctx, tx, w, reason)
	case errors.Is(err, link.ErrAgentStartsNotReady):
		const later = "The machine is not ready for a start."
		return later, false, p.workflows.KeepWaiting(ctx, tx, w, later)
	}
	_, _, isStep := w.StepOf()
	// The server itself asks for a step and for the first start of a project, and nobody else does it again.
	own := isStep || w.First()
	if err != nil {
		sentence, refused := refusalSentence(err)
		if !refused {
			return "", false, err
		}
		if passes(err) || own && !refusedByWorkflow(err) {
			// A shortage of accounts, models or files can pass.
			if own && !refusedByWorkflow(err) {
				at := w
				at.MachineID = agents.RefusedMachine(err, w.MachineID)
				if sentence, err = workflow.StartProblem(ctx, tx, at, sentence); err != nil {
					return "", false, err
				}
			}
			return sentence, unanswered(err), p.workflows.KeepWaiting(ctx, tx, w, sentence)
		}
		if refusal := (*workflow.Refusal)(nil); errors.As(err, &refusal) {
			w.Failure = refusal.Failure
		}
		if req := new(linkv1.CallToolRequest); !own && proto.Unmarshal(w.Request, req) == nil {
			if err := discoveryWaits(ctx, tx, w.LeadID, req.GetStartWorker(), sentence); err != nil {
				return "", false, err
			}
		}
		if err := p.workflows.EndWaiting(ctx, tx, w, "refused", sentence, ""); err != nil || own {
			return "", false, err
		}
		return "", false, service.SendNotice(ctx, tx, w.MachineID, w.LeadID, w.LeadID, "The start of "+w.Place+" failed. The queued_start_id is "+w.ID+". "+sentence)
	}
	if err := p.workflows.EndWaiting(ctx, tx, w, "started", "", agentID); err != nil || own {
		return "", false, err
	}
	// A fresh command is still waiting on the runner. An existing process
	// accepted the assignment immediately, so no later start report will come.
	if name == "" {
		return "", false, nil
	}
	return "", false, service.SendNotice(ctx, tx, w.MachineID, w.LeadID, w.LeadID, "The queued_start_id "+w.ID+" started on "+name+", with the worker_id "+agentID+".")
}

func (p *Part) startWaiting(ctx context.Context, tx *store.Tx, service *agents.Service, w workflow.QueuedStart) (id, name string, err error) {
	if w.First() {
		if p.firstStart == nil {
			return "", "", errNoFirstStart
		}
		return w.LeadID, "", p.firstStart(ctx, tx, w)
	}
	if step, attempt, ok := w.StepOf(); ok {
		prepared, err := workflow.PrepareStep(ctx, tx, w)
		if err != nil {
			return "", "", err
		}
		started, err := service.StartWorker(ctx, tx, w.MachineID, agents.WorkerStart{LeadID: w.LeadID, Agent: w.Place, RunID: w.RunID, Step: step, Attempt: attempt,
			Task: prepared.Message, ReviewedSubjectID: prepared.Subject, AssignmentLabel: prepared.Name, StartPoint: prepared.Branch, StartPointAgent: prepared.BranchAgent, Queued: true})
		return started.ID, started.Name, err
	}
	req := &linkv1.CallToolRequest{}
	if err := proto.Unmarshal(w.Request, req); err != nil {
		return "", "", err
	}
	// The lead can have lost its authority since it asked.
	if err := workflow.Authorize(ctx, tx, req); err != nil {
		return "", "", err
	}
	reply, err := p.run(ctx, tx, w.MachineID, req)
	if reply.GetStartWorker().GetState() == "started" {
		name = reply.GetStartWorker().GetName()
	}
	return reply.GetStartWorker().GetWorkerId(), name, err
}

var errNoFirstStart = errors.New("the first start of a project has no launcher")

// passes reports whether a refusal names a shortage that ends without a change of the run.
func passes(err error) bool {
	var own *workflow.Refusal
	var worker *agents.WorkerRefusal
	return errors.As(err, &own) && own.Passes || errors.As(err, &worker) && worker.Passes || unanswered(err)
}

// unanswered reports whether a start waits for the answer of a machine about its own task, which holds
// back no other start.
func unanswered(err error) bool {
	var work *board.Refusal
	return errors.As(err, &work) && work.Passes
}

// refusedByWorkflow reports whether the run itself refuses a start, which another try does not change.
func refusedByWorkflow(err error) bool {
	var own *workflow.Refusal
	var worker *agents.WorkerRefusal
	return errors.As(err, &own) || errors.As(err, &worker) && (worker.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED ||
		worker.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
}

// refusalSentence returns the sentence of a refusal of a rule, and false for a fault.
func refusalSentence(err error) (string, bool) {
	var worker *agents.WorkerRefusal
	var own *workflow.Refusal
	var work *board.Refusal
	switch {
	case errors.As(err, &worker):
		return worker.Sentence, true
	case errors.As(err, &own):
		return own.Sentence, true
	case errors.As(err, &work):
		return work.Sentence, true
	case modelpolicy.Refusal(err):
		return err.Error(), true
	}
	return "", false
}
