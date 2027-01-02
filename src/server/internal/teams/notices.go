package teams

import (
	"context"
	"errors"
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

// Notices turns actionable changes into board posts in the originating transaction.
type Notices struct {
	importBoard *board.Board

	// stall is the time without output after which a worker is called stalled, for the notice's text.
	stall interface{ WorkerStall() time.Duration }
}

func (n *Notices) SetImportBoard(b *board.Board) { n.importBoard = b }

// NewNotices makes the notices over the Agents part.
func NewNotices(service *agents.Service) *Notices {
	return &Notices{stall: service}
}

// LeadChanged moves an import on after a change of its lead.
func (n *Notices) LeadChanged(ctx context.Context, tx *store.Tx, c agents.WorkerChange) error {
	if n.importBoard == nil {
		return nil
	}
	if err := discoveryNotStarted(ctx, tx, c); err != nil {
		return err
	}
	if err := discoveryFinalized(ctx, tx, c); err != nil {
		return err
	}
	if c.Kind == agents.WorkerTurnEnded && c.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		return n.importBoard.ContinueImport(ctx, tx, c.WorkerID)
	}
	return nil
}

// WorkerChanged observes a committed lifecycle transition. Normal turn
// completion is history, never a message. Only typed review processing,
// discovery and actionable recovery can create work here.
func (n *Notices) WorkerChanged(ctx context.Context, tx *store.Tx, c agents.WorkerChange) error {
	b := n.importBoard
	if b == nil {
		return nil
	}
	finished := c.Kind == agents.WorkerTurnEnded && c.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	if c.ProjectLead {
		if err := n.LeadChanged(ctx, tx, c); err != nil || finished {
			return err
		}
	}
	a, err := board.ReadAgent(ctx, tx, c.WorkerID)
	if err != nil {
		return err
	}
	if c.Kind == agents.WorkerStarted {
		return workerStartNotice(ctx, tx, b, c, a)
	}
	endedTurn := c.Kind == agents.WorkerTurnEnded && c.Outcome != linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT
	if a.Role == "reviewer" && b.ImportReviewReply != nil && c.Kind == agents.WorkerTurnEnded && !endedTurn {
		// Usage exhaustion suspends an unanswered review. A saved verdict
		// is final even if the reviewer ran out of usage before signing off.
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$1 AND answer<>'')", a.ID).Scan(&endedTurn); err != nil {
			return err
		}
	}
	if a.Role == "reviewer" && b.ImportReviewReply != nil && (endedTurn || c.Kind == agents.WorkerEnded) {
		lead, assigned, err := b.ImportReviewReply(ctx, tx, a.ID, finished)
		if err != nil {
			return err
		}
		if assigned {
			if lead != "" {
				return b.ContinueImport(ctx, tx, lead)
			}
			return nil
		}
	}
	again := ""
	if a.Role == "explorer" || a.Role == "builder" {
		var discovery bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_discovery WHERE worker_id=$1 AND state IN ('working','interrupted'))", a.ID).Scan(&discovery); err != nil {
			return err
		}
		if discovery {
			var report string
			if finished {
				report, err = agents.LastTurnText(ctx, tx, a.ID)
				if err != nil {
					return err
				}
			}
			if err := discoveryChanged(ctx, tx, c, report); err != nil {
				return err
			}
			if finished && strings.TrimSpace(report) != "" {
				return b.WorkerEvent(ctx, tx, a.ID, c.LeadID, "", "discovery/"+a.ID, discoveryReady(a.ID), linkv1.PostKind_POST_KIND_HANDOFF)
			}
			if c.Kind == agents.WorkerStalled {
				again = " Its discovery is open again. A new explorer for the same discovery_part replaces it."
			}
			if finished {
				return b.WorkerEvent(ctx, tx, a.ID, c.LeadID, "", "empty/"+a.ID, "Discovery returned no evidence. Recover assignment "+a.ID+".", linkv1.PostKind_POST_KIND_BLOCKED)
			}
		} else if a.Role == "explorer" && c.RequestedStart == "" {
			// Explorers only run numbered discovery assignments. A reported
			// or superseded worker no longer owns the discovery result.
			return nil
		}
	}
	if finished {
		return nil
	}
	// A failure before the first turn must reach the caller even when a
	// recovery sweep owns the task or an import review is assigned.
	if c.Kind == agents.WorkerEnded && c.State == "failed" && c.RequestedStart != "" && c.OwnerStoppedStart == "" {
		return workerStartNotice(ctx, tx, b, c, a)
	}
	var task, detail string
	lead := c.LeadID
	if !c.ProjectLead {
		held, ok, err := board.HeldTask(ctx, tx, c.WorkerID)
		if err != nil {
			return err
		}
		if c.Kind == agents.WorkerEnded && c.OwnerStoppedStart != "" {
			return b.WorkerEvent(ctx, tx, a.ID, lead, held.ID, "owner-stop/"+c.OwnerStoppedStart, "The owner stopped "+a.Name+".", linkv1.PostKind_POST_KIND_BLOCKED)
		}
		if ok && (c.Kind == agents.WorkerEnded || c.Kind == agents.WorkerTurnEnded && c.Outcome == linkv1.TurnOutcome_TURN_OUTCOME_FAILED) {
			// The sweep owns this assignment, including its one replacement.
			return nil
		}
		if ok {
			task = held.ID
			detail = " Recover task " + held.Label + "."
		}
		current, recovery, err := board.ImportWorkerRecovery(ctx, tx, c.WorkerID)
		if err != nil {
			return err
		}
		if current != "" {
			lead = current
			detail = " " + recovery
		}
	}
	if c.Kind == agents.WorkerEnded && c.FailureReason == "account_unreadable" {
		if supervised, err := agents.SupervisesStart(ctx, tx, a.ID); err != nil || supervised {
			return err
		}
	}
	reason := ""
	switch c.Kind {
	case agents.WorkerStalled:
		reason = agents.StallNotice(a.Name, n.stall.WorkerStall()) + again
	case agents.WorkerTurnEnded:
		switch c.Outcome {
		case linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
			return nil
		}
		reason = a.Name + " needs recovery because " + turnEndPhrase(c.Outcome) + "."
	case agents.WorkerEnded:
		var retired bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM worker_retirements WHERE agent_id=$1)", a.ID).Scan(&retired); err != nil || retired {
			return err
		}
		if c.State == "stopped" && detail == "" {
			var unfinished bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teams tm JOIN sprints s ON s.id=ANY(tm.sprint_ids)
      WHERE tm.id=$1 AND NOT tm.deleted AND s.phase_id<>'done')
      OR EXISTS(SELECT 1 FROM import_discovery WHERE worker_id=$1 AND state='interrupted')`, a.ID).Scan(&unfinished); err != nil || !unfinished {
				return err
			}
		}
		reason = a.Name + " stopped with work outstanding."
		if c.State == "failed" {
			reason = a.Name + " failed. " + FailureSentence(c.FailureReason)
		}
	default:
		return nil
	}
	if c.ProjectLead {
		reason = "Project " + a.ProjectID + ". " + reason
	}
	key := "recovery/" + a.ID + "/" + strconv.FormatInt(c.Turn, 10)
	if c.Kind == agents.WorkerStalled {
		key = "stall/" + key
	}
	return b.WorkerEvent(ctx, tx, a.ID, lead, task, key, reason+detail, linkv1.PostKind_POST_KIND_BLOCKED)
}

// The launch ID distinguishes successive starts of the same reviewer. The
// board saves the event key and the decision to wake the caller together.
func workerStartNotice(ctx context.Context, tx *store.Tx, b *board.Board, c agents.WorkerChange, a board.Agent) error {
	key, kind := "worker-started/", linkv1.PostKind_POST_KIND_HANDOFF
	text := a.Name + " started."
	if c.Kind == agents.WorkerEnded {
		key, kind = "worker-failed/", linkv1.PostKind_POST_KIND_BLOCKED
		text = a.Name + " failed. " + FailureSentence(c.FailureReason)
	}
	text += " The worker_id is " + a.ID + "."
	if c.QueuedStart != "" {
		text += " The queued_start_id is " + c.QueuedStart + "."
	}
	return b.WorkerEvent(ctx, tx, a.ID, c.LeadID, "", key+c.RequestedStart, text, kind)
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
	if text == "" || n.importBoard == nil {
		return nil
	}
	kind := linkv1.PostKind_POST_KIND_NOTE
	if notice.Kind == projects.MergeRefused {
		kind = linkv1.PostKind_POST_KIND_BLOCKED
	}
	return n.importBoard.WorkerEvent(ctx, tx, notice.LeadAgentID, agentID, "", "", text, kind)
}

// mergeNoticeText composes the server's fixed notice of one change of a merge. Only project metadata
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
