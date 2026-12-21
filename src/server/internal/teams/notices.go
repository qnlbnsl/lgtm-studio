package teams

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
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
	importBoard *board.Board
	sender      NoticeSender
	// stall is the time without output after which a worker is called stalled, for the notice's text.
	stall interface{ WorkerStall() time.Duration }
}

func (n *Notices) SetImportBoard(b *board.Board) { n.importBoard = b }

// NewNotices makes the notices over the Agents part.
func NewNotices(service *agents.Service) *Notices {
	return &Notices{sender: service, stall: service}
}

// RegisterNotices installs the notices as the Agents part's function for changes of workers, and
// the wait notices. Call it once, before the server serves.
func RegisterNotices(service *agents.Service) {
	service.RegisterWorkerChanges(NewNotices(service).WorkerChanged)
	service.RegisterWaitNotices(WaitNotice)
}

// WaitNotice composes the notice of a lead's waiting workers, which the Agents part's sweep
// delivers without storing it. Issue 1904.
func WaitNotice(_ context.Context, _ *store.Tx, change agents.WorkerChange) (string, error) {
	text := waitNotice(change.Waiting)
	if text == "" {
		return "", nil
	}
	return cutNotice(text), nil
}

// WorkerChanged stores the notice of one change of a worker for its lead. It runs in the write of
// the change, which holds the lock of the machine.
func (n *Notices) WorkerChanged(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
	if change.ProjectLead {
		if n.importBoard != nil && change.Kind == agents.WorkerTurnEnded && change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			if err := n.importBoard.ContinueImport(ctx, tx, change.WorkerID); err != nil {
				return err
			}
		}
		return n.projectLeadChanged(ctx, tx, change)
	}
	worker, err := agents.WorkerOf(ctx, tx, change.LeadID, change.WorkerID)
	if err != nil {
		return err
	}
	var answer string
	var cut bool
	if change.Kind == agents.WorkerTurnEnded && change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		full, err := agents.LastTurnText(ctx, tx, change.WorkerID)
		if err != nil {
			return err
		}
		if n.importBoard != nil && worker.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
			if handled, err := n.importBoard.ApplyImportReview(ctx, tx, worker.ID, full); err != nil || handled {
				return err
			}
		}
		answer, cut = agents.AnswerPreview(full, noticeAnswerBytes)
	}
	if n.importBoard != nil && (worker.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER || worker.Role == webv1.AgentRole_AGENT_ROLE_BUILDER) {
		if err := discoveryChanged(ctx, tx, change, answer); err != nil {
			return err
		}
	}
	text := noticeText(change, worker.Name, worker.Role, answer, cut, n.stall.WorkerStall())
	if text == "" {
		return nil
	}
	if change.Kind == agents.WorkerEnded && n.importBoard != nil {
		// A completed task already notified its lead. Its routine cleanup
		// is not another request for the lead's attention.
		if change.State == "stopped" {
			var retired bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM worker_retirements WHERE agent_id=$1)", change.WorkerID).Scan(&retired); err != nil {
				return err
			}
			if retired {
				return nil
			}
		}
		current, recovery, err := board.ImportWorkerRecovery(ctx, tx, change.WorkerID)
		if err != nil {
			return err
		}
		if current != "" {
			return n.sender.SendNotice(ctx, tx, change.MachineID, current, change.WorkerID, cutNotice(withTaskLines(text, recovery)))
		}
	}
	lines, err := noticeTaskLines(ctx, tx, change)
	if err != nil {
		return err
	}
	return n.sender.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, cutNotice(withTaskLines(text, lines)))
}

// noticeTaskLinesBytes is the most bytes of the lines that name the tasks a worker finished in one
// turn. With the worker's answer of at most noticeAnswerBytes, a notice stays within noticeBytes.
const noticeTaskLinesBytes = 16_384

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
		// The lines of finished tasks stay within noticeTaskLinesBytes, so that a worker that
		// finishes many tasks in one turn cannot make a notice larger than a message.
		size, left := 0, 0
		finished, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var sprint, number int
			var title string
			var outcome int32
			if err := row.Scan(&sprint, &number, &title, &outcome); err != nil {
				return "", err
			}
			line := "It finished task " + strconv.Itoa(sprint) + "." + strconv.Itoa(number) + ", " + title + ": " +
				outcomeWord(linkv1.TaskOutcome(outcome)) + "."
			if left > 0 || size+len(line)+1 > noticeTaskLinesBytes {
				left++
				return "", nil
			}
			size += len(line) + 1
			return line, nil
		})
		if err != nil {
			return "", err
		}
		lines = slices.DeleteFunc(finished, func(line string) bool { return line == "" })
		if left == 1 {
			lines = append(lines, "It finished 1 more task in this turn, which this notice does not name.")
		} else if left > 1 {
			lines = append(lines, "It finished "+strconv.Itoa(left)+" more tasks in this turn, which this notice does not name.")
		}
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
	return noticeBody(change, name+" ("+roleLabel(role)+")", answer, cut, stall)
}

// noticeBody composes the notice of one change of the agent that who names.
func noticeBody(change agents.WorkerChange, who, answer string, cut bool, stall time.Duration) string {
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
	case webv1.AgentRole_AGENT_ROLE_EXPLORER:
		return "explorer"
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

// noticeBytes is the most bytes of a notice, which a message to a lead allows.
const noticeBytes = 32_768

// projectLeadChanged stores the notice of one change of a project's lead for the repository agent
// that started the project. The notice names the project. It carries no task lines, because the
// tasks of a project belong to its own lead.
func (n *Notices) projectLeadChanged(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
	var project, name string
	err := tx.QueryRow(ctx, "SELECT id, name FROM projects WHERE lead_agent_id = $1", change.WorkerID).Scan(&project, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var answer string
	var cut bool
	if change.Kind == agents.WorkerTurnEnded && change.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		if answer, cut, err = agents.LastAnswer(ctx, tx, change.WorkerID, noticeAnswerBytes); err != nil {
			return err
		}
	}
	text := noticeBody(change, projectLeadName(name, project), answer, cut, n.stall.WorkerStall())
	if text == "" {
		return nil
	}
	return n.sender.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, text)
}

// projectLeadName names a project's lead in a notice, by the project's name and identifier.
func projectLeadName(name, project string) string {
	return "The lead of project " + strconv.Quote(name) + " (" + project + ")"
}

// MergeChanged stores the notice of one change of a project's merge for the agent of the project's
// repository, on that agent's machine. A repository without an agent has no notice. The Projects
// part calls it in the write of the change.
func (n *Notices) MergeChanged(ctx context.Context, tx *store.Tx, notice projects.MergeNotice) error {
	var agentID, machineID string
	err := tx.QueryRow(ctx, `
SELECT a.id, a.machine_id FROM projects p JOIN agents a ON a.id = p.lead_agent_id
WHERE p.repository_id = $1 AND p.kind = 'repository' AND NOT p.archived`, notice.RepositoryID).Scan(&agentID, &machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	text := mergeNoticeText(notice)
	if text == "" {
		return nil
	}
	return n.sender.SendNotice(ctx, tx, machineID, agentID, notice.LeadAgentID, text)
}

// mergeNoticeText composes the server's fixed notice of one change of a merge. Only the owner's note
// and the names of conflicted files come from outside the server, and the text stays within the
// bytes of a message.
func mergeNoticeText(notice projects.MergeNotice) string {
	project := "project " + strconv.Quote(notice.ProjectName) + " (" + notice.ProjectID + ")"
	merge := notice.Merge
	target := strconv.Quote(merge.GetTarget())
	var text string
	switch notice.Kind {
	case projects.MergeApproved:
		text = "The owner approved the merge of " + project + " into " + target + ", and the merge has started."
	case projects.MergeDeclined:
		text = "The owner declined the merge of " + project + " into " + target + "."
		if note := merge.GetDeclineNote(); note != "" {
			text += "\nThe owner's note:\n\n" + note
		}
	case projects.MergeMerged:
		if commit := merge.GetMergeCommit(); commit != "" {
			text = "The " + project + " was merged into " + target + " with the merge commit " + commit + "."
		} else {
			text = "The " + project + " was merged into " + target + " already, so no merge commit was made."
		}
	case projects.MergeRefused:
		text = "The merge of " + project + " into " + target + " was refused: " + mergeRefusalPhrase(merge.GetRefusal()) + "."
		if paths := merge.GetConflictedPaths(); len(paths) > 0 {
			text += "\nThe conflicted files are:"
			for _, path := range paths {
				text += "\n- " + path
			}
			if merge.GetConflictedPathsCut() {
				text += "\nMore files conflicted than are listed."
			}
		}
	default:
		return ""
	}
	return cutNotice(text)
}

// mergeRefusalPhrase says why a merge was refused.
func mergeRefusalPhrase(reason webv1.MergeRefusalReason) string {
	switch reason {
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING:
		return "the main checkout is absent"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_CHANGED:
		return "the main checkout failed its checks"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY:
		return "the main checkout is not a Git repository"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY:
		return "the main checkout holds another repository"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_TARGET_MISSING:
		return "the target branch does not exist"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_BRANCH_MISSING:
		return "the project's branch does not exist"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_TARGET_BUSY:
		return "the target branch is checked out in another worktree"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_CLEAN:
		return "the checkout that holds the target branch has a change"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT:
		return "the merge conflicted and was undone"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_TIMED_OUT:
		return "the merge took longer than 60 seconds and was undone"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNKNOWN:
		return "its outcome is unknown, so the main checkout may be half merged"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_TAKEN:
		return "the machine did not take the merge"
	case webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_MACHINE_REMOVED:
		return "the machine was removed"
	default:
		return "Git could not merge"
	}
}

// cutNotice cuts a notice at a whole character so that it fits in a message.
func cutNotice(text string) string {
	const cutLine = "\n[The notice is cut here.]"
	if len(text) <= noticeBytes {
		return text
	}
	end := noticeBytes - len(cutLine)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + cutLine
}
