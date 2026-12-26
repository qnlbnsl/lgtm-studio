package agents

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Workers expose waits on demand. Only an unresolved permission that
// the lead can answer gets a delayed board handoff.
const waitNoticeFirst = 2 * time.Minute

// waitTextBytes is the most bytes of a wait's short text.
const waitTextBytes = 256

// RequestWait is an open request of an agent, as the Requests part reads it.
type RequestWait struct {
	// ID is the server's identifier of the request, which answer_worker names.
	ID string
	// Question is true for a question and false for a permission request.
	Question bool
	// Action is the action of a permission request, and unspecified for a question.
	Action linkv1.RequestAction
	// Text is the request's short text as the website shows it. The Agents part screens it.
	Text string
	// AskedAt is when the agent asked.
	AskedAt time.Time
	// Open is the number of the agent's open requests, at least 1.
	Open int
	// Answerer is who may answer the request: the lead when the lead's own level would let it do the
	// same action without asking, and the owner otherwise. The Requests part decides it.
	Answerer linkv1.WorkerWaitAnswerer
	// Dialog is true for a dialog of an interactive agent's program, which the owner answers in the
	// agent's terminal. ID is then the agent's identifier. Issue 1931.
	Dialog bool
}

// WaitingWorker is one waiting worker that a notice to its lead names. Wait is the oldest of its
// requests that the lead may answer, and Wait.Open counts those requests.
type WaitingWorker struct {
	ID, Name string
	Role     webv1.AgentRole
	Wait     RequestWait
}

// waitsOf reads the open requests of each agent of requestIDs, oldest first and screened, through
// the Requests part. Each carries the count of the agent's open requests. An agent of dialogIDs
// without an open request waits at the shown dialog of its program when it has one (issue 1931):
// an agent with an open request is shown by the request and not a second time by its dialog. An
// agent that waits for neither has no entry. Without the hook only dialogs wait.
func (s *Service) waitsOf(ctx context.Context, q machines.Querier, requestIDs, dialogIDs []string) (map[string][]RequestWait, error) {
	waits := map[string][]RequestWait{}
	if s.requests.Waits != nil && len(requestIDs) > 0 {
		var err error
		if waits, err = s.requests.Waits(ctx, q, requestIDs); err != nil {
			return nil, err
		}
		if waits == nil {
			waits = map[string][]RequestWait{}
		}
	}
	dialogs, err := dialogWaits(ctx, q, dialogIDs)
	if err != nil {
		return nil, err
	}
	for id, dialog := range dialogs {
		if len(waits[id]) == 0 {
			waits[id] = []RequestWait{dialog}
		}
	}
	for id, open := range waits {
		if len(open) == 0 {
			delete(waits, id)
			continue
		}
		for i := range open {
			if open[i].Dialog {
				continue
			}
			open[i].Text = waitText(open[i].Text)
			open[i].Open = len(open)
			if open[i].Answerer != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD {
				open[i].Answerer = linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER
			}
		}
	}
	return waits, nil
}

// leadWait is what a notice to the lead names of a waiting worker: the oldest of the requests
// that the lead may answer, with their count. It returns false when the lead may answer none, so
// that a request that only the owner can answer sends the lead no notice (issue 1904).
func leadWait(open []RequestWait) (RequestWait, bool) {
	// A worker that waits at a dialog is named too, with the statement that it is answered in the
	// worker's terminal (issue 1931).
	if len(open) == 1 && open[0].Dialog {
		return open[0], true
	}
	var first RequestWait
	count := 0
	for _, wait := range open {
		if wait.Answerer != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD {
			continue
		}
		if count == 0 {
			first = wait
		}
		count++
	}
	first.Open = count
	return first, count > 0
}

// withWaits adds the wait of each working worker, and the dialog of each living worker, with or
// without a turn (review round 1, finding 5).
func (s *Service) withWaits(ctx context.Context, q machines.Querier, workers []Worker) error {
	var working, living []string
	for _, worker := range workers {
		switch worker.State {
		case webv1.AgentState_AGENT_STATE_WORKING:
			working = append(working, worker.ID)
			living = append(living, worker.ID)
		case webv1.AgentState_AGENT_STATE_STARTING, webv1.AgentState_AGENT_STATE_IDLE:
			living = append(living, worker.ID)
		}
	}
	waits, err := s.waitsOf(ctx, q, working, living)
	if err != nil {
		return err
	}
	for i := range workers {
		if open, ok := waits[workers[i].ID]; ok {
			oldest := open[0]
			workers[i].Wait = &oldest
			workers[i].Requests = open
		}
	}
	return nil
}

// ReadWorker reads one worker that the lead started, with its wait, as WorkerOf does.
func (s *Service) ReadWorker(ctx context.Context, q machines.Querier, leadID, workerID string) (Worker, error) {
	worker, err := WorkerOf(ctx, q, leadID, workerID)
	if err != nil {
		return Worker{}, err
	}
	workers := []Worker{worker}
	if err := s.withWaits(ctx, q, workers); err != nil {
		return Worker{}, err
	}
	w := &workers[0]
	// WorkerOf has checked the parent relationship. Read only a public agent
	// message of the current turn, never tool payloads, notes or owner input.
	err = q.QueryRow(ctx, `SELECT a.last_output_at, u.began_at, l.branch, coalesce(m.text,''), m.began_at,
 coalesce(tool.tool_kind,0), coalesce(tool.tool_status,0)
 FROM agents a JOIN agents l ON l.id=a.started_by_agent_id
 LEFT JOIN thread_items u ON u.agent_id=a.id AND u.number=a.active_turn AND u.kind='user'
 LEFT JOIN thread_items m ON m.agent_id=a.id AND m.number=(
 SELECT i.number FROM thread_items i WHERE i.agent_id=a.id AND i.turn=a.active_turn
 AND i.kind='agent' AND trim(i.text)<>'' ORDER BY i.number DESC LIMIT 1)
 LEFT JOIN thread_items tool ON tool.agent_id=a.id AND tool.number=(
 SELECT j.number FROM thread_items j WHERE j.agent_id=a.id AND j.turn=a.active_turn
 AND j.kind='tools' AND j.tool_status IN (1,2) ORDER BY j.number DESC LIMIT 1)
 WHERE a.id=$1 AND l.id=$2`, workerID, leadID).Scan(&w.LastOutputAt, &w.TurnStartedAt, &w.ParentBranch, &w.Progress, &w.ProgressAt, &w.ActiveTool, &w.ActiveToolStatus)
	if err != nil {
		return Worker{}, err
	}
	if len(w.Progress) > 2048 {
		w.Progress = strings.ToValidUTF8(w.Progress[:2048], "")
		w.ProgressCut = true
	}
	return *w, nil
}

// ListWorkers reads the workers that the lead started, with their waits, as the package's
// ListWorkers does.
func (s *Service) ListWorkers(ctx context.Context, q machines.Querier, leadID string) ([]Worker, error) {
	workers, err := listWorkers(ctx, q, leadID, s.WorkerBoard != nil)
	if err != nil {
		return nil, err
	}
	return workers, s.withWaits(ctx, q, workers)
}

// waitText screens a request's text as the website shows it in one line: the first line that
// holds text, without control characters or invalid bytes, at most waitTextBytes, cut at a
// complete character.
func waitText(text string) string {
	text = strings.ToValidUTF8(text, "�")
	line := ""
	for candidate := range strings.SplitSeq(text, "\n") {
		if candidate = strings.TrimSpace(candidate); candidate != "" {
			line = candidate
			break
		}
	}
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
	if len(line) > waitTextBytes {
		cut := waitTextBytes
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = line[:cut]
	}
	return strings.TrimSpace(line)
}

// waitingWorkerRows are the living workers of living leads, which may wait: a working worker for a
// request, and any living worker at a dialog of its program (issue 1931). machineID limits them to
// the leads of one machine, or is empty for every machine.
const waitingWorkerRows = `
SELECT l.machine_id, w.started_by_agent_id, w.id, w.name, w.role, w.state = 'working'
FROM agents w JOIN agents l ON l.id = w.started_by_agent_id
WHERE w.role IN ('explorer', 'builder', 'test_writer', 'reviewer', 'team_lead')
    AND w.state IN ('starting', 'working', 'idle') AND l.state IN ('starting', 'working', 'idle')
    AND ($1 = '' OR l.machine_id = $1)
ORDER BY w.started_by_agent_id, w.id`

type waitCandidate struct {
	MachineID, LeadID, ID, Name, Role string
	Working                           bool
}

// waitingWorkers reads the workers that wait, by lead, on the leads' machine, or on every machine
// when machineID is empty, with the machine of each lead.
func (s *Service) waitingWorkers(ctx context.Context, q machines.Querier, machineID string) (map[string][]WaitingWorker, map[string]string, error) {
	rows, err := q.Query(ctx, waitingWorkerRows, machineID)
	if err != nil {
		return nil, nil, err
	}
	candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitCandidate])
	if err != nil {
		return nil, nil, err
	}
	working, living := make([]string, 0, len(candidates)), make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Working {
			working = append(working, candidate.ID)
		}
		living = append(living, candidate.ID)
	}
	waits, err := s.waitsOf(ctx, q, working, living)
	if err != nil {
		return nil, nil, err
	}
	byLead, leadMachines := map[string][]WaitingWorker{}, map[string]string{}
	for _, candidate := range candidates {
		wait, ok := leadWait(waits[candidate.ID])
		if !ok || wait.Dialog || wait.ID == "" {
			continue
		}
		byLead[candidate.LeadID] = append(byLead[candidate.LeadID], WaitingWorker{
			ID: candidate.ID, Name: candidate.Name, Role: agentRoles[candidate.Role], Wait: wait,
		})
		leadMachines[candidate.LeadID] = candidate.MachineID
	}
	return byLead, leadMachines, nil
}

func (s *Service) waitMachines(ctx context.Context, q machines.Querier) ([]string, error) {
	_, leadMachines, err := s.waitingWorkers(ctx, q, "")
	if err != nil {
		return nil, err
	}
	var told []string
	for _, machine := range leadMachines {
		told = append(told, machine)
	}
	slices.Sort(told)
	return slices.Compact(told), nil
}

func (s *Service) watchWaits(ctx context.Context, tx *store.Tx, machineID string, checkedAt time.Time) error {
	if s.WorkerBoard == nil {
		return nil
	}
	byLead, _, err := s.waitingWorkers(ctx, tx, machineID)
	if err != nil {
		return err
	}
	for lead, workers := range byLead {
		if err := sweepEach(ctx, tx, "wait of a worker", workers, func(w WaitingWorker) string { return w.ID }, func(tx *store.Tx, worker WaitingWorker) error {
			wait := worker.Wait
			if checkedAt.Before(wait.AskedAt.Add(s.limits.WaitFirst)) {
				return nil
			}
			text := "Review permission request " + wait.ID + " with read_worker for " + worker.ID + " and decide with answer_worker."
			return s.WorkerBoard.WorkerEvent(ctx, tx, worker.ID, lead, "", "permission/"+wait.ID, text, linkv1.PostKind_POST_KIND_BLOCKED)
		}); err != nil {
			return err
		}
	}
	return nil
}
