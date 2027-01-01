package agents

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// closingStep says what the session of an agent does next.
type closingStep int

const (
	// closingSettled lets the session close. No report is owed, or its exception is recorded.
	closingSettled closingStep = iota
	// closingAsked keeps the session open for the one turn of its report.
	closingAsked
	// closingLater keeps the session as it is. The agent or its machine cannot take a message at this
	// moment, and the next sweep decides again.
	closingLater
)

// machineGoneAfter is how long a machine may be away before Studio closes sessions on it without
// asking for their reports.
const machineGoneAfter = 5 * time.Minute

// settleSession decides whether the session of an idle agent may close. An agent that owes its
// closing report is asked for it first, in a turn of its own. The server asks, so every harness and
// run mode behaves alike. closes is true when the agent stops afterwards. The caller holds the lock
// of the machine.
func (s *Service) settleSession(ctx context.Context, tx *store.Tx, machineID, agentID string, closes bool) (closingStep, error) {
	if s.Closings == nil {
		return closingSettled, nil
	}
	step, request, err := s.Closings.Next(ctx, tx, agentID)
	if err != nil {
		return closingLater, err
	}
	switch step {
	case settings.ClosingSettled:
		return closingSettled, nil
	case settings.ClosingWaits:
		return closingAsked, nil
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return closingLater, err
	}
	if held, err := s.actionMachineHeld(ctx, tx, machine); err != nil {
		return closingLater, err
	} else if !held {
		away := s.started
		if machine.LastSeenAt != nil && machine.LastSeenAt.After(away) {
			away = *machine.LastSeenAt
		}
		if time.Since(away) < machineGoneAfter {
			return closingLater, nil
		}
		return closingSettled, s.Closings.NotAsked(ctx, tx, agentID, "not_delivered")
	}
	lead := actionLead{agentID: agentID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1", agentID).
		Scan(&lead.startID, &lead.state, &lead.activeTurn); err != nil {
		return closingLater, err
	}
	if lead.activeTurn != nil {
		return closingLater, nil
	}
	if release, err := idleReleaseOf(ctx, tx, agentID); err != nil {
		return closingLater, err
	} else if release != "" {
		if out, err := s.accountOutOfUsage(ctx, tx, agentID); err != nil {
			return closingLater, err
		} else if out {
			return closingSettled, s.Closings.NotAsked(ctx, tx, agentID, "usage_limit")
		}
		next := idleNextReport
		if closes {
			next = idleNextReportAndStop
		}
		return closingAsked, s.wakeFor(ctx, tx, machineID, agentID, next)
	}
	// The request gives no new work, so it needs no assignment. The task of a finished worker is no
	// longer its own. closingRequestAllowed checks the start again before the machine receives it.
	text, err := s.Closings.Text(ctx, tx, agentID, request)
	if err != nil {
		return closingLater, err
	}
	delivered, err := s.deliverValidatedMessage(ctx, tx, machineID, lead,
		MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO, closingRequestID: request}, text, nil, false, false)
	switch {
	case errors.Is(err, errActionStopping):
		return closingSettled, nil
	case errors.Is(err, errActionStarting), errors.Is(err, errModeChanging):
		return closingLater, nil
	case errors.Is(err, errUsageHeld):
		return closingSettled, s.Closings.NotAsked(ctx, tx, agentID, "usage_limit")
	case err != nil:
		return closingLater, err
	}
	return closingAsked, s.Closings.Asked(ctx, tx, agentID, request, int64(delivered.Turn), closes)
}

// retireWorker stops a worker whose work was accepted, after its closing report.
func (s *Service) retireWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) error {
	if step, err := s.settleSession(ctx, tx, machineID, workerID, true); err != nil || step != closingSettled {
		return err
	}
	return s.StopWorker(ctx, tx, machineID, leadID, workerID)
}

// CloseWorker stops a worker for its lead. An idle worker that owes its closing report files it
// first and stops right after that turn. closing is then true, and a message tells the lead when the
// worker has ended. A worker in another turn, or with open work, stops now.
func (s *Service) CloseWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) (closing bool, err error) {
	worker, err := s.stoppableWorker(ctx, tx, leadID, workerID)
	if err != nil {
		return false, err
	}
	if s.Closings != nil && s.WorkerBoard != nil && !worker.Final() {
		if _, err := s.registry.TryLock(ctx, tx, worker.MachineID); err != nil {
			return false, err
		}
		if closing, err = s.closeAfterReport(ctx, tx, worker.MachineID, workerID); err != nil {
			return false, err
		}
		if closing {
			return true, s.Closings.AwaitPlace(ctx, tx, worker.MachineID, workerID, leadID)
		}
	}
	return false, s.StopWorker(ctx, tx, machineID, leadID, workerID)
}

// closeAfterReport reports whether a worker files its closing report before it stops.
func (s *Service) closeAfterReport(ctx context.Context, tx *store.Tx, machineID, workerID string) (bool, error) {
	var state string
	var active *int64
	if err := tx.QueryRow(ctx, "SELECT state, active_turn FROM agents WHERE id = $1", workerID).Scan(&state, &active); err != nil {
		return false, err
	}
	if active != nil {
		request, hidden, err := s.closingTurn(ctx, tx, workerID, *active)
		return request.Stands && request.Closes && hidden, err
	}
	if state != "idle" {
		return false, nil
	}
	if owes, err := s.Closings.Owes(ctx, tx, workerID); err != nil || !owes {
		return false, err
	}
	// The mark lets the sweep finish what cannot be asked at this moment.
	if retires, err := s.WorkerBoard.RetireWorker(ctx, tx, workerID); err != nil || !retires {
		return false, err
	}
	step, err := s.settleSession(ctx, tx, machineID, workerID, true)
	return step != closingSettled, err
}

// repositoryQuiet is how long a repository agent stays quiet after its work before Studio counts the
// work as finished. The owner may follow up on an answer at once, and no phase says that it is done.
const repositoryQuiet = 10 * time.Minute

// closeLeads asks each lead whose work is done for its closing report. The lead stays idle after it,
// because the owner may still write to it. While its machine is away, the lead is not asked. A
// project lead that ended before its finished project got a report leaves an interruption.
func (s *Service) closeLeads(ctx context.Context, now time.Time) error {
	if s.Closings == nil {
		return nil
	}
	// The lead of a finished project owes its report from then on, unless its profile files none.
	owes := func(ctx context.Context, q machines.Querier, lead board.DoneLead) (bool, error) {
		if lead.Finished {
			return s.Closings.Files(ctx, q, lead.ID)
		}
		return s.Closings.Owes(ctx, q, lead.ID)
	}
	return s.WorkerBoard.CloseLeads(ctx, now.Add(-repositoryQuiet), owes, func(ctx context.Context, tx *store.Tx, lead board.DoneLead) error {
		if waits, err := awaitingPause(ctx, tx, lead.ID); err != nil || waits {
			return err
		}
		if lead.Finished {
			if err := s.Closings.Finished(ctx, tx, lead.ID); err != nil {
				return err
			}
		}
		if lead.MachineGone {
			return s.Closings.MachineRemoved(ctx, tx, lead.Machine)
		}
		if state := lead.State; state == "stopped" || state == "failed" {
			return s.Closings.Ended(ctx, tx, lead.ID, state, false)
		}
		machine, err := s.registry.Lock(ctx, tx, lead.Machine)
		if err != nil {
			return err
		}
		if held, err := s.actionMachineHeld(ctx, tx, machine); err != nil || !held {
			return err
		}
		_, err = s.settleSession(ctx, tx, lead.Machine, lead.ID, false)
		return err
	})
}

// outputWorked records a tool call that changed, removed or moved a file, or that ran a command. A
// command counts when it has ended, also with an error, because nobody judges what it changed. It is
// saved with the tool call, so that it survives an end of the program right after it.
func (s *Service) outputWorked(ctx context.Context, tx *store.Tx, agentID string, turn int64, item savedOutput) error {
	if s.Closings == nil || item.toolStatus == nil {
		return nil
	}
	status := linkv1.ToolStatus(*item.toolStatus)
	switch linkv1.ToolKind(item.toolKind) {
	case linkv1.ToolKind_TOOL_KIND_EDIT, linkv1.ToolKind_TOOL_KIND_DELETE, linkv1.ToolKind_TOOL_KIND_MOVE:
		if status != linkv1.ToolStatus_TOOL_STATUS_COMPLETED {
			return nil
		}
	case linkv1.ToolKind_TOOL_KIND_EXECUTE:
		if status != linkv1.ToolStatus_TOOL_STATUS_COMPLETED && status != linkv1.ToolStatus_TOOL_STATUS_FAILED {
			return nil
		}
	default:
		return nil
	}
	return s.Closings.Used(ctx, tx, agentID, turn)
}

// closingTurn reads the request that the turn asked, and whether the turn held nothing else. A
// message that joined the turn makes its answer an ordinary one.
func (s *Service) closingTurn(ctx context.Context, tx *store.Tx, agentID string, turn int64) (request settings.Request, hidden bool, err error) {
	if s.Closings == nil {
		return request, false, nil
	}
	if request, err = s.Closings.RequestTurn(ctx, tx, agentID, turn); err != nil || !request.Asked() {
		return request, false, err
	}
	err = tx.QueryRow(ctx, `
SELECT NOT EXISTS (SELECT 1 FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'user' AND number <> $2)`, agentID, turn).Scan(&hidden)
	return request, hidden, err
}

// closeAfterTurn stops an agent right after the turn of its closing report, so that it holds its
// place no longer than that turn. A message that reached the agent keeps it open, and so does work
// that came after the request, which gets a request of its own. The caller holds the lock of the
// machine.
func (s *Service) closeAfterTurn(ctx context.Context, tx *store.Tx, machineID, agentID string, hidden bool) error {
	lead := actionLead{agentID: agentID}
	if waits, err := awaitingPause(ctx, tx, agentID); err != nil || waits {
		return err
	}
	var quiet bool
	if err := tx.QueryRow(ctx, `
SELECT start_id, state, active_turn, NOT EXISTS (SELECT 1 FROM agent_waiting_messages q WHERE q.agent_id = a.id)
    AND NOT EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id = a.id)
FROM agents a WHERE id = $1`, agentID).Scan(&lead.startID, &lead.state, &lead.activeTurn, &quiet); err != nil {
		return err
	}
	open := !hidden || !quiet || lead.state != "idle"
	if !open {
		step, err := s.settleSession(ctx, tx, machineID, agentID, true)
		if err != nil || step == closingAsked {
			return err
		}
		open = step == closingLater
	}
	if open {
		// The team works again, so a later idle time may close it.
		_, err := tx.Exec(ctx, "DELETE FROM team_idle_closes WHERE team_lead_id = $1", agentID)
		return err
	}
	return s.stopClosed(ctx, tx, machineID, lead)
}

func (s *Service) stopClosed(ctx context.Context, tx *store.Tx, machineID string, lead actionLead) error {
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if err := s.stopAgent(ctx, tx, machine, lead); err != nil && !errors.Is(err, errActionEnded) {
		return err
	}
	return nil
}

// EndClosings ends every turn of a request for a closing report that was cancelled, that did not end
// in time, or that is gone, also when its report was saved. The agent stops when it was closing. A
// lead that stays open only gets its turn cancelled. The change of the recording preference calls
// it, and so does every sweep.
func (s *Service) EndClosings(ctx context.Context, now time.Time) error {
	if s.Closings == nil {
		return nil
	}
	var due []settings.ClosingAgent
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) (err error) {
		due, err = s.Closings.Overdue(ctx, tx, now)
		return err
	}); err != nil {
		return err
	}
	var failure error
	for _, agent := range due {
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return s.endClosing(ctx, tx, agent, now)
		}); err != nil {
			sweepFailed(ctx, "closing report", agent.AgentID, err)
			failure = err
		}
	}
	return failure
}

func (s *Service) endClosing(ctx context.Context, tx *store.Tx, agent settings.ClosingAgent, now time.Time) error {
	if _, err := s.registry.Lock(ctx, tx, agent.MachineID); err != nil {
		return err
	}
	if waits, err := awaitingPause(ctx, tx, agent.AgentID); err != nil || waits {
		return err
	}
	turn, active, err := s.Closings.Expire(ctx, tx, agent.AgentID, now, func(turn int64) (bool, error) {
		_, hidden, err := s.closingTurn(ctx, tx, agent.AgentID, turn)
		return !hidden, err
	})
	if err != nil || turn == 0 {
		return err
	}
	request, err := s.Closings.RequestTurn(ctx, tx, agent.AgentID, turn)
	if err != nil {
		return err
	}
	if !active {
		if !request.Closes {
			return nil
		}
		return s.closeAfterTurn(ctx, tx, agent.MachineID, agent.AgentID, true)
	}
	lead := actionLead{agentID: agent.AgentID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1", agent.AgentID).
		Scan(&lead.startID, &lead.state, &lead.activeTurn); err != nil {
		return err
	}
	if request.Closes {
		return s.stopClosed(ctx, tx, agent.MachineID, lead)
	}
	return s.cancelReply(ctx, tx, agent.MachineID, lead, uint64(turn))
}

// closingRequestAllowed decides about the command of a request for a closing report. asked is false
// for every other message.
func (s *Service) closingRequestAllowed(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, item uint64) (allowed, asked bool, err error) {
	if s.Closings == nil {
		return false, false, nil
	}
	request, err := s.Closings.RequestTurn(ctx, tx, agentID, int64(item))
	if err != nil || !request.Stands || s.modelPolicy == nil {
		return request.Stands, request.Asked(), err
	}
	selection, err := s.modelPolicy.Selection(ctx, tx, agentID, startID)
	if err != nil || selection == nil {
		return err == nil, true, err
	}
	if err := modelpolicy.CheckRunner(ctx, tx, machineID, false); err != nil {
		return false, true, nil
	}
	err = s.modelPolicy.VerifiedProcess(ctx, tx, agentID, startID)
	if modelpolicy.Refusal(err) {
		return false, true, nil
	}
	return err == nil, true, err
}

// closingEnded marks the closing report of an agent that stopped or failed before it. An automatic
// resume never repeats a request that the end interrupted. Studio asks again when the resumed
// session closes.
func (s *Service) closingEnded(ctx context.Context, tx *store.Tx, agentID, state string) error {
	if s.Closings == nil {
		return nil
	}
	var resumes bool
	var last int64
	if err := tx.QueryRow(ctx, "SELECT resume_mark IS NOT NULL, last_turn FROM agents WHERE id = $1", agentID).Scan(&resumes, &last); err != nil {
		return err
	}
	if resumes {
		request, err := s.Closings.RequestTurn(ctx, tx, agentID, last)
		if err != nil {
			return err
		}
		if request.Asked() {
			if _, err := tx.Exec(ctx, `
UPDATE agents SET resume_mark = 'without_turn' WHERE id = $1 AND session_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM agent_waiting_messages WHERE agent_id = $1 AND NOT (usage_held AND NOT dispatched))`, agentID); err != nil {
				return err
			}
		}
	}
	if err := s.Closings.Ended(ctx, tx, agentID, state, resumes); err != nil {
		return err
	}
	var machineID string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID); err != nil {
		return err
	}
	return s.placesFreed(ctx, tx, machineID)
}

// AwaitPlace makes a lead whose start was refused wait for the machine or for the agent that holds
// the branch. The refused start released the lock of that machine, so the place may be free by now.
// The lock is taken again here, and the lead hears at once when it is.
func (s *Service) AwaitPlace(ctx context.Context, tx *store.Tx, refusal *WorkerRefusal, leadID string) error {
	_, err := s.registry.TryLock(ctx, tx, refusal.MachineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return s.SendNotice(ctx, tx, refusal.MachineID, leadID, leadID, placeGone)
	}
	if err != nil {
		return err
	}
	if err := s.Closings.AwaitPlace(ctx, tx, refusal.MachineID, refusal.HolderID, leadID); err != nil {
		return err
	}
	return s.placesFreed(ctx, tx, refusal.MachineID)
}

// placesFreed tells each lead that waits for a place on the machine when that place is free. A lead
// that cannot be told keeps its wait, and the next sweep tries again. The caller holds the lock of the
// machine.
func (s *Service) placesFreed(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.Closings == nil {
		return nil
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
		return err
	}
	// The place of an agent that Studio resumes stays taken.
	var held uint32
	if err := tx.QueryRow(ctx, `
SELECT count(*) FROM agents WHERE machine_id = $1
    AND (state NOT IN ('failed', 'stopped') OR holds_folder OR resume_mark IS NOT NULL)`, machineID).Scan(&held); err != nil {
		return err
	}
	room := held < facts.GetAgentLimit()
	places, err := s.Closings.FreePlaces(ctx, tx, machineID, room)
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "free place", places, func(p settings.FreePlace) string { return p.LeadID }, func(tx *store.Tx, place settings.FreePlace) error {
		text := machine.Name + " has a free place for an agent."
		if place.Agent != "" {
			text = place.Agent + " has ended. Its place is free."
		}
		if err := s.Closings.Heard(ctx, tx, machineID, place, room); err != nil {
			return err
		}
		return s.SendNotice(ctx, tx, machineID, place.LeadID, place.LeadID, text)
	})
}

// placeGone names no machine, because its record is gone by then.
const placeGone = "The machine without a free place was removed, so no place there becomes free."

// placesGone tells each living lead that waits for a place on a removed machine. A lead that ended
// hears it from the sweep after its resume.
func (s *Service) placesGone(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.Closings == nil {
		return nil
	}
	leads, err := s.Closings.PlacesGone(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "place on a removed machine", leads, func(lead string) string { return lead }, func(tx *store.Tx, lead string) error {
		if err := s.Closings.HeardGone(ctx, tx, machineID, lead); err != nil {
			return err
		}
		return s.SendNotice(ctx, tx, machineID, lead, lead, placeGone)
	})
}

// checkPlaces finds the places that became free in any other way, such as a higher limit of the
// machine, and those of a lead that was resumed, whose machine may be removed by now.
func (s *Service) checkPlaces(ctx context.Context) error {
	if s.Closings == nil {
		return nil
	}
	var waited []string
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) (err error) {
		waited, err = s.Closings.WaitedMachines(ctx, tx)
		return err
	}); err != nil {
		return err
	}
	var failure error
	for _, machineID := range waited {
		if err := s.sweepWrites(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := s.registry.Lock(ctx, tx, machineID); errors.Is(err, machines.ErrNoMachine) {
				return s.placesGone(ctx, tx, machineID)
			}
			return s.placesFreed(ctx, tx, machineID)
		}); err != nil {
			sweepFailed(ctx, "places on a machine", machineID, err)
			failure = err
		}
	}
	return failure
}
