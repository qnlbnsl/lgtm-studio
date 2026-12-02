package teams

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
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
	lines, err := noticeTaskLines(ctx, tx, change)
	if err != nil {
		return err
	}
	return n.sender.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, withTaskLines(text, lines))
}

// noticeTaskLines composes the lines of a notice about the worker's tasks on the board. The notice
// of a turn names each task that the worker finished in that turn with its outcome, and the task it
// still holds unfinished. The notice of a worker that stopped or failed names the task whose claim
// stays with it. Other notices have no such lines. The Board part owns the tables of tasks.
func noticeTaskLines(ctx context.Context, tx *store.Tx, change agents.WorkerChange) (string, error) {
	var lines []string
	switch change.Kind {
	case agents.WorkerTurnEnded:
		// A task was finished in the turn when the worker's finish came after the turn's first item.
		rows, err := tx.Query(ctx, `
SELECT s.number, t.number, t.title, e.outcome
FROM task_events e
JOIN tasks t ON t.id = e.task_id
JOIN sprints s ON s.id = t.sprint_id
WHERE e.agent_id = $1 AND e.kind = $3 AND e.outcome IS NOT NULL
    AND e.at >= (SELECT min(i.began_at) FROM thread_items i WHERE i.agent_id = $1 AND i.turn = $2)
ORDER BY e.at, s.number, t.number, e.number`, change.WorkerID, change.Turn, int32(webv1.TaskEventKind_TASK_EVENT_KIND_FINISHED))
		if err != nil {
			return "", err
		}
		finished, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var sprint, number int
			var title string
			var outcome int32
			err := row.Scan(&sprint, &number, &title, &outcome)
			return "It finished task " + strconv.Itoa(sprint) + "." + strconv.Itoa(number) + ", " + title + ": " +
				outcomeWord(linkv1.TaskOutcome(outcome)) + ".", err
		})
		if err != nil {
			return "", err
		}
		lines = finished
		held, found, err := board.HeldTask(ctx, tx, change.WorkerID)
		if err != nil {
			return "", err
		}
		if found {
			lines = append(lines, "It still holds task "+held.Label+", "+held.Title+", unfinished.")
		}
	case agents.WorkerEnded:
		held, found, err := board.HeldTask(ctx, tx, change.WorkerID)
		if err != nil {
			return "", err
		}
		if found {
			lines = append(lines, "Its claim of task "+held.Label+", "+held.Title+", stays with it.")
		}
	}
	return strings.Join(lines, "\n"), nil
}

// withTaskLines puts the task lines of a notice after its first line, so that the worker's answer
// still follows after an empty line.
func withTaskLines(text, lines string) string {
	if lines == "" {
		return text
	}
	first, rest, found := strings.Cut(text, "\n")
	if !found {
		return text + "\n" + lines
	}
	return first + "\n" + lines + "\n" + rest
}

// outcomeWord names the outcome of a finished task in a notice.
func outcomeWord(outcome linkv1.TaskOutcome) string {
	switch outcome {
	case linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE:
		return "complete"
	case linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED:
		return "blocked"
	case linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF:
		return "handoff"
	default:
		return "finished"
	}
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
