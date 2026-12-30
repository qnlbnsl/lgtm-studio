package board

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Stage 1, part 3, sprint B: reviews of the other vendor and tests written first. The cap of a
// team's points was removed by the owner's decision of 2026-12-06 (issue 1635).
//
// When a build or tests task finishes as complete and the sprint's workflow has agent review on,
// the task goes to review and keeps its holder. The server adds a review task to the same sprint.
// The reviewer's pass makes the subject done. Its request for changes returns the subject to its
// last holder, who hears the review's summary.

// maxGrade is the highest grade of a review.
const maxGrade = 10

// reviewDoneWhen is the "done when" check of a review task that the server adds.
const reviewDoneWhen = "Finish the review with finish_task as complete, with the verdict pass or changes, a grade from 0 to 10, " +
	"and the flags of the model ledger that the work earned."

var (
	errReviewOwnWork = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ROLE_MISMATCH,
		"The worker holds or finished the task under review, and the holder of a task never reviews it.")
	errTestsAuthor = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_AUTHOR,
		"The worker wrote the tests of this build task, and tests are written first, so another worker builds it.")
)

// sprintSettings returns the settings of the copy of the workflow that a sprint keeps.
func sprintSettings(ctx context.Context, q querier, sprintID string) (*webv1.WorkflowSettings, error) {
	var sum []byte
	if err := q.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = $1", sprintID).Scan(&sum); err != nil {
		return nil, err
	}
	w, err := workflow.Kept(ctx, q, sum)
	if err != nil {
		return nil, err
	}
	return w.GetSettings(), nil
}

// vendorOf returns the vendor of an agent's harness and model, by the selection registry.
func vendorOf(harness, model string) string {
	if harness == "" {
		return ""
	}
	return selection.ShippedVendor(harness, model)
}

// With agent review on, every completed task except a review gets its own review.
func goesToReview(ctx context.Context, q querier, task taskRow) (bool, error) {
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW {
		return false, nil
	}
	settings, err := sprintSettings(ctx, q, task.SprintID)
	if err != nil || settings.GetAgentReview() {
		return settings.GetAgentReview(), err
	}
	// Explicitly scheduled reviews still need a submission when automatic
	// review is disabled for the rest of this workflow.
	var scheduled bool
	err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE subject_task_id=$1 AND state='queued')", task.ID).Scan(&scheduled)
	return scheduled, err
}

// lastHolder returns the agent that holds a task, or that last finished it as complete.
func lastHolder(ctx context.Context, q querier, taskID string) (string, error) {
	var holder *string
	err := q.QueryRow(ctx, "SELECT coalesce(holder_agent_id, completed_by_agent_id) FROM tasks WHERE id = $1", taskID).Scan(&holder)
	return deref(holder), err
}

// checkTaker returns the refusal that stops one worker from taking a task, before the rules of
// its role: the holder of a task never holds its review, and with tests written first the author
// of a build task's tests never takes the build task.
func checkTaker(ctx context.Context, q querier, task taskRow, workerID string) error {
	if task.SubjectID != nil {
		subject, found, err := readTask(ctx, q, task.ProjectID, *task.SubjectID)
		if err != nil {
			return err
		}
		if !found || subject.State != stateReview {
			return invalid("Wait for the author to submit this task for review.")
		}
		if subject.Holder != nil && *subject.Holder == workerID {
			return errReviewOwnWork
		}
	}
	if task.TestsTaskID == nil {
		return nil
	}
	settings, err := sprintSettings(ctx, q, task.SprintID)
	if err != nil || !settings.GetTestsFirst() {
		return err
	}
	var author *string
	err = q.QueryRow(ctx, "SELECT completed_by_agent_id FROM tasks WHERE id = $1", *task.TestsTaskID).Scan(&author)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if deref(author) == workerID {
		return errTestsAuthor
	}
	return nil
}

// checkReviewFinish checks the verdict, the grade and the flags of a finish. Only a review task
// has them, and only with the outcome complete. A review task
// finishes as complete only with a verdict.
func checkReviewFinish(task taskRow, req *linkv1.FinishTaskRequest) error {
	verdict := req.GetVerdict()
	given := verdict != linkv1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED || req.Grade != nil || len(req.GetFlags()) > 0
	complete := req.GetOutcome() == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE
	switch {
	case given && task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW:
		return invalid("Only a review task has a verdict, a grade and flags.")
	case given && !complete:
		return invalid("A review gives its verdict, grade and flags only when it finishes as complete. " +
			"When the work needs repair, finish with the outcome complete and the verdict changes.")
	case verdict != linkv1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED && linkv1.ReviewVerdict_name[int32(verdict)] == "":
		return invalid("The verdict must be pass or changes.")
	case task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && complete && verdict == linkv1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED:
		return invalid("A review finishes as complete with the verdict pass or changes.")
	case req.Grade != nil && req.GetGrade() > maxGrade:
		return invalid("The grade of a review is from 0 to 10.")
	}
	seen := map[linkv1.LedgerFlag]bool{}
	for _, flag := range req.GetFlags() {
		if flag == linkv1.LedgerFlag_LEDGER_FLAG_UNSPECIFIED || linkv1.LedgerFlag_name[int32(flag)] == "" || seen[flag] {
			return invalid("Each flag must be one of the model ledger's five flags, named once.")
		}
		seen[flag] = true
	}
	return nil
}

// addReviewTask adds the review task of a subject that went to review. Its title is "Review" and
// the subject's label, its complexity is the subject's, and its brief holds the subject's brief,
// "done when" checks, summary and commit, within 16 kibibytes. The summary is cut first; the
// reviewer reads the rest with read_task.
func addReviewTask(ctx context.Context, tx *store.Tx, subject taskRow, summary string, tested *taskTestEvidence) error {
	var head strings.Builder
	head.WriteString("Review task " + subject.label() + ", " + subject.Title + ", a " + kindWord(subject.Kind) + " task.\n")
	head.WriteString("Its identifier: " + subject.ID + "\n")
	switch {
	case subject.Commit != nil:
		head.WriteString("Its commit: " + *subject.Commit + "\n")
	case subject.HeadCommit != nil:
		head.WriteString("Its commit: " + *subject.HeadCommit + ", the head of its holder's checkout at the finish. Its holder named none.\n")
	default:
		head.WriteString("Its commit: unknown.\n")
	}
	if tested != nil {
		if len(tested.Accepted) > 0 {
			fmt.Fprintf(&head, "Studio verified the failures of run %s on the base. Read the subject with read_task for all comparisons. ", tested.RunID)
			var details strings.Builder
			for _, a := range tested.Accepted {
				fmt.Fprintf(&details, "%s on %s failed on %s in run %s with %q. ", a.SuiteKey, a.Os, a.BaseCommit, a.BaseRunId, a.Tests)
				if details.Len() > 2048 {
					break
				}
			}
			head.WriteString(cut(details.String(), 2048))
		} else if tested.Failed {
			fmt.Fprintf(&head, "Test run %s reported a failed test. Check that each new test failed on its assertion. ", tested.RunID)
		} else {
			fmt.Fprintf(&head, "Test run %s passed. ", tested.RunID)
		}
		if tested.Proof == "passed" {
			head.WriteString("The tests caught every planted change. ")
		} else if tested.Proof != "" {
			fmt.Fprintf(&head, "Mutation proof is %s. ", tested.Proof)
		}
		if len(tested.ChangedTests) > 0 {
			fmt.Fprintf(&head, "The builder changed an accepted test in %q. Review the replacement before accepting it. ", tested.ChangedTests[0])
		}
		fmt.Fprintf(&head, "Test time was %s. Wall time was %s.\n",
			time.Duration(tested.TestMS)*time.Millisecond, time.Duration(tested.WallMS)*time.Millisecond)
	}
	head.WriteString(acceptance.Instructions(taskChecks(subject.ID, subject.Title, subject.DoneWhen)))
	head.WriteString("Put findings in the findings field of finish_task, each with the severity minor, major or blocker. A pass takes only minor findings.\n")
	head.WriteString("\nIts brief:\n" + subject.Brief + "\n")
	if subject.DoneWhen != "" {
		head.WriteString("\nIts \"done when\" checks:\n" + subject.DoneWhen + "\n")
	}
	head.WriteString("\nThe summary of its holder:\n")
	const tail = "\n\nThe summary is cut here. Read the whole task with read_task."
	brief := head.String()
	if room := maxBriefBytes - len(brief); len(summary) <= room {
		brief += summary
	} else {
		brief = cut(brief+summary, maxBriefBytes-len(tail)) + tail
	}
	// Supply the actual submission to an early review, preserving the lead's brief.
	var scheduled string
	var instructions string
	lookup := tx.QueryRow(ctx, "SELECT id,brief FROM tasks WHERE subject_task_id=$1 AND state='queued' ORDER BY number LIMIT 1", subject.ID).Scan(&scheduled, &instructions)
	if lookup == nil {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET brief=$2 WHERE id=$1", scheduled, cut(brief+"\n"+instructions, maxBriefBytes)); err != nil {
			return err
		}
		return addEvent(ctx, tx, scheduled, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_EDITED, note: "The author submitted the work for review."})
	}
	if !errors.Is(lookup, pgx.ErrNoRows) {
		return lookup
	}
	spec := &linkv1.TaskSpec{
		Title: "Review " + subject.label(), Brief: brief, Kind: linkv1.TaskKind_TASK_KIND_REVIEW, DoneWhen: reviewDoneWhen,
		Complexity: subject.Complexity, WorkArea: subject.WorkArea, ComplexityReason: "Review of the saved subject classification.",
	}
	id, _, err := insertTask(ctx, tx, subject.ProjectID, subject.SprintID, spec, nil, false)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE tasks SET subject_task_id = $2 WHERE id = $1", id, subject.ID); err != nil {
		return err
	}
	return addEvent(ctx, tx, id, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_ADDED,
		note: "LGTM Studio added the review of task " + subject.label() + "."})
}

// checkReviewDrop returns the refusal of the drop of a review task that the server added for a
// subject that is in review. Only the review's verdict moves the subject out of review, so the
// drop would leave the subject in review for good, and the gates tasks_done and review_closed
// would never be met. The lead gives the review to another reviewer with assign_task instead.
func checkReviewDrop(ctx context.Context, q querier, review taskRow) error {
	if review.SubjectID == nil {
		return nil
	}
	subject, found, err := readTask(ctx, q, review.ProjectID, *review.SubjectID)
	if err != nil || !found || subject.State != stateReview {
		return err
	}
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, "Task "+subject.label()+
		" waits in review for this review task, and only the review's verdict moves it, so the review task is not dropped.")
}

// settleSubject applies a review's verdict to its subject while the subject is in review. A pass
// makes it done. A request for changes returns it to its last holder: claimed, or blocked when the
// holder holds another claimed task or cannot resume its assignment. With model policy,
// only the original verified assignment receives the review's summary.
func (b *Board) settleSubject(ctx context.Context, tx *store.Tx, review taskRow, reviewer Agent, req *linkv1.FinishTaskRequest) error {
	subject, found, err := readTask(ctx, tx, review.ProjectID, *review.SubjectID)
	if err != nil || !found || subject.State != stateReview || subject.Holder == nil {
		return err
	}
	grade := ""
	if req.Grade != nil {
		grade = ", with the grade " + strconv.Itoa(int(req.GetGrade()))
	}
	if req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS {
		if err := freezeAcceptedTests(ctx, tx, subject.ID, review.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state = 'done', holder_agent_id = NULL WHERE id = $1", subject.ID); err != nil {
			return err
		}
		if err := retireWorker(ctx, tx, *subject.Holder); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, subject.ID, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_REVIEWED, agent: &reviewer,
			note: "Review " + review.label() + " passed it" + grade + "."}); err != nil {
			return err
		}
		if b.OnTaskCompleted != nil {
			commit := ""
			if subject.Commit != nil {
				commit = *subject.Commit
			}
			return b.OnTaskCompleted(ctx, tx, subject.ID, commit)
		}
		return nil
	}
	p, _, err := readProject(ctx, tx, subject.ProjectID)
	if err != nil {
		return err
	}
	holder := *subject.Holder
	state := stateClaimed
	if holds, err := holdsClaim(ctx, tx, holder); err != nil {
		return err
	} else if holds {
		state = stateBlocked
	} else if p.Import {
		// A sibling task may have taken the files during independent review.
		if err := checkReady(ctx, tx, subject); err != nil {
			var refusal *Refusal
			if !errors.As(err, &refusal) {
				return err
			}
			state = stateBlocked
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE tasks SET state = $2 WHERE id = $1", subject.ID, state); err != nil {
		return err
	}
	// Continuations require a claimed task and its original, verified assignment.
	// Keep the verdict but block the task if its author can no longer take it.
	if state == stateClaimed && b.modelPolicy != nil {
		if err := b.modelPolicy.ReturnForChanges(ctx, tx, holder, subject.ID); errors.Is(err, modelpolicy.ErrAssignment) {
			state = stateBlocked
			if _, err := tx.Exec(ctx, "UPDATE tasks SET state = 'blocked' WHERE id = $1", subject.ID); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if err := addEvent(ctx, tx, subject.ID, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_REVIEWED, agent: &reviewer,
		note: "Review " + review.label() + " asked for changes" + grade + "."}); err != nil {
		return err
	}
	// A stranded claim goes to the current sprint lead, including after takeover.
	target := holder
	kind := linkv1.PostKind_POST_KIND_HANDOFF
	text := "Review " + review.label() + " asks for changes to your task " + subject.label() + ". The task is yours again.\n" + req.GetSummary()
	if subject.HolderEnded || state == stateBlocked {
		target, err = sprintTeam(ctx, tx, subject.SprintID)
		if err != nil {
			return err
		}
		kind = linkv1.PostKind_POST_KIND_BLOCKED
		text = "Review " + review.label() + " requested changes to task " + subject.label() + ". Recover the claim.\n"
		if p.Import {
			open, err := importOpenTasks(ctx, tx, subject.SprintID, holder, 4096)
			if err != nil {
				return err
			}
			text += open
		}
	}
	recipient, err := ReadAgent(ctx, tx, target)
	if err != nil {
		return err
	}
	key, err := taskEventKey(ctx, tx, subject.ID)
	if err != nil {
		return err
	}
	return b.transition(ctx, tx, p, reviewer, recipient, &subject, key, excerpt(text, maxPostBytes, review.ID), kind)
}

// maxMessageBytes is the longest message that an agent receives.
const maxMessageBytes = 32 << 10

// markReviewVendor records whether the holder of a review task runs on the vendor of its subject's
// holder.
func markReviewVendor(ctx context.Context, tx *store.Tx, task taskRow, worker Agent) error {
	if task.SubjectID == nil {
		return nil
	}
	holder, err := lastHolder(ctx, tx, *task.SubjectID)
	if err != nil || holder == "" {
		return err
	}
	subjectHolder, err := ReadAgent(ctx, tx, holder)
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return nil
	}
	if err != nil {
		return err
	}
	same := selection.SameVendor(selection.ShippedVendor(subjectHolder.Harness, subjectHolder.ModelID), selection.ShippedVendor(worker.Harness, worker.ModelID))
	_, err = tx.Exec(ctx, "UPDATE tasks SET same_vendor = $2 WHERE id = $1", task.ID, same)
	return err
}

// ReviewStart is what the start of a reviewer on a review task needs: the vendor of its subject's
// holder, the workflow's rule for the reviewer's vendor, and the start point of its worktree.
type ReviewStart struct {
	// SubjectID is the task under review.
	SubjectID string
	// SubjectAgent is the subject's holder, or its last holder, and SubjectVendor is the vendor of that agent.
	SubjectAgent, SubjectVendor string
	// Rule is the review_vendor setting of the sprint's workflow.
	Rule webv1.ReviewVendorRule
	// StartPoint is the reviewed commit: the one that the subject names, or else the head of its
	// holder's checkout at the finish. It is empty when neither is known.
	StartPoint string
}

// ReviewOf returns the start of a reviewer on a review task that the server added for a subject.
// found is false for any other task. The Teams part calls it before start_worker starts a reviewer.
func ReviewOf(ctx context.Context, q querier, taskID string) (ReviewStart, bool, error) {
	task, found, err := readTask(ctx, q, "", taskID)
	if err != nil || !found || task.SubjectID == nil {
		return ReviewStart{}, false, err
	}
	subject, found, err := readTask(ctx, q, task.ProjectID, *task.SubjectID)
	if err != nil || !found {
		return ReviewStart{}, false, err
	}
	settings, err := sprintSettings(ctx, q, task.SprintID)
	if err != nil {
		return ReviewStart{}, false, err
	}
	review := ReviewStart{SubjectID: subject.ID, Rule: settings.GetReviewVendor(), StartPoint: subject.revision()}
	holder, err := lastHolder(ctx, q, subject.ID)
	if err != nil {
		return ReviewStart{}, false, err
	}
	if holder != "" {
		agent, err := ReadAgent(ctx, q, holder)
		if err != nil {
			return ReviewStart{}, false, err
		}
		review.SubjectAgent = holder
		review.SubjectVendor = selection.ShippedVendor(agent.Harness, agent.ModelID)
	}
	return review, true, nil
}
