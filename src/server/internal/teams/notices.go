package teams

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// noticeAnswerBytes is the most of a worker's last answer that a notice of a finished turn carries.
const noticeAnswerBytes = 4096

// NoticeSender stores a notice as a message to a lead, or keeps it waiting until the lead can
// receive it. The Agents part implements it.
type NoticeSender interface {
	SendNotice(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) error
}

// Notices tells a lead about the changes of its workers, without the lead asking. The Agents part
// calls WorkerChanged in the write of each change, so the notice is stored in that write.
type Notices struct {
	sender NoticeSender
	// stall is the time without output after which a worker is called stalled, for the notice's text.
	stall interface{ WorkerStall() time.Duration }
}

// NewNotices makes the notices over the Agents part.
func NewNotices(service *agents.Service) *Notices {
	return &Notices{sender: service, stall: service}
}

// RegisterNotices installs the notices as the Agents part's function for changes of workers. Call
// it once, before the server serves.
func RegisterNotices(service *agents.Service) {
	service.RegisterWorkerChanges(NewNotices(service).WorkerChanged)
}

// WorkerChanged stores the notice of one change of a worker for its lead. It runs in the write of
// the change, which holds the lock of the machine.
func (n *Notices) WorkerChanged(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
	worker, err := agents.WorkerOf(ctx, tx, change.LeadID, change.WorkerID)
	if err != nil {
		return err
	}
	var answer string
	var cut bool
	if change.Kind == agents.WorkerTurnEnded && change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		answer, cut, err = agents.LastAnswer(ctx, tx, change.WorkerID, noticeAnswerBytes)
		if err != nil {
			return err
		}
	}
	text := noticeText(change, worker.Name, worker.Role, answer, cut, n.stall.WorkerStall())
	if text == "" {
		return nil
	}
	return n.sender.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, text)
}

// noticeText composes the server's fixed notice of one change. Its first line names the worker,
// its role and what happened. A worker's answer follows after an empty line. Only the answer comes
// from a harness, and it passed the client's filter. An unknown change has no notice.
func noticeText(change agents.WorkerChange, name string, role webv1.AgentRole, answer string, cut bool, stall time.Duration) string {
	who := name + " (" + roleLabel(role) + ")"
	switch change.Kind {
	case agents.WorkerTurnEnded:
		if change.Outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			return who + " ended its turn: " + turnEndPhrase(change.Outcome) + "."
		}
		if answer == "" {
			return who + " finished its turn with no answer."
		}
		line := who + " finished its turn."
		if cut {
			line += " Its answer is cut after 4 kibibytes."
		}
		return line + "\n\n" + answer
	case agents.WorkerEnded:
		if change.State == "failed" {
			return who + " errored. " + FailureSentence(change.FailureReason)
		}
		return who + " stopped."
	case agents.WorkerStalled:
		return stallNotice(who, stall)
	default:
		return ""
	}
}

// roleLabel names a worker's role in a notice.
func roleLabel(role webv1.AgentRole) string {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return "builder"
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return "test writer"
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return "reviewer"
	default:
		return "worker"
	}
}

// turnEndPhrase says how a turn ended in another way than finished.
func turnEndPhrase(outcome linkv1.TurnOutcome) string {
	switch outcome {
	case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED:
		return "the turn was cancelled"
	case linkv1.TurnOutcome_TURN_OUTCOME_REFUSED:
		return "the harness refused the turn"
	case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
		return "the harness has no usage left"
	case linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT:
		return "the harness is signed out"
	case linkv1.TurnOutcome_TURN_OUTCOME_FAILED:
		return "the turn errored"
	default:
		return "the turn ended for another reason"
	}
}
