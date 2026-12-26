package linktest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// One clean plan round ends the plan review. A product defect still holds the
// sprint until the product rounds and the owner's decisions are complete.
// The reviewer reads the owner's exclusion from a new worker session.
func TestPartThreeCRounds(t *testing.T) {
	t.Parallel()
	governed := newSweepFixture(t, time.Hour)
	configureGovernedLead(t, governed.sprintSixFixture, true)
	f, settings := &partThreeCFixture{partThreeBFixture: governed.partThreeBFixture}, governed.settings
	if _, err := settings.ConfigureSessionReports(t.Context(), partThreeBKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
	call := func(tool, result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: result + "-args"})
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			turn := []sprintSevenAction{
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "written", Arguments: map[string]any{
					"statements": []any{
						map[string]any{"text": "The lexer reads every token."},
						map[string]any{"text": "The parser reads every statement."},
						map[string]any{"text": "Approve every parse.", "proposed": true, "failure_prevented": "Unseen output.",
							"owner_work": "Check each parse.", "can_defer": true},
					}}}),
				sevenWait(partThreeAAgreed),
				stageTwoCompaction("after-agreement", "in_progress"),
				stageTwoCompaction("after-agreement", "completed"),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
			}
			turn = append(turn, call("start_review_round", "p1"), call("add_tasks", "p1-added"), call("start_worker", "p1-worker"), call("close_review_round", "p1-closed"),
				call("start_review_round", "p2"),
				call("move_sprint", "built"), call("move_sprint", "verified"), call("move_sprint", "reviewed"),
				call("start_review_round", "r1"), call("add_tasks", "r1-added"), call("assign_task", "r1-worker"), call("close_review_round", "r1-closed"),
				call("start_review_round", "r2"), call("add_tasks", "r2-added"), call("assign_task", "r2-worker"), call("close_review_round", "r2-closed"),
				call("start_review_round", "r3"), call("add_tasks", "r3-added"), call("read_task", "lead-scope"),
				call("assign_task", "r3-assigned"),
				call("close_review_round", "r3-closed"),
				call("move_sprint", "early"),
				call("start_review_round", "r4"), call("add_tasks", "r4-added"), call("assign_task", "r4-assigned"),
				call("close_review_round", "r4-closed"),
				call("start_review_round", "r5-refused"),
				call("start_review_round", "r5"), call("add_tasks", "r5-added"), call("assign_task", "r5-assigned"),
				call("close_review_round", "r5-closed"),
				call("start_review_round", "r6-refused"),
				call("move_sprint", "handed"),
				call("stop_worker", "stopped"),
				sevenText("the lead ran the reviews"))
			config.Turns = [][]sprintSevenAction{turn}
		case 1:
			// One independent reviewer receives each assignment in a separate turn.
			config.Turns = [][]sprintSevenAction{
				{call("read_task", "scope"), call("finish_task", "p1-pass"), sevenText("plan reviewed")},
				{call("finish_task", "r1-pass"), sevenText("first product review")},
				{call("finish_task", "r2-pass"), sevenText("second product review")},
				{call("finish_task", "r3-found"), sevenText("the reviewer reviewed round 3")},
				{call("finish_task", "r4-found"), sevenText("the reviewer reviewed round 4")},
				{call("finish_task", "r5-found"), sevenText("the reviewer reviewed round 5")},
				{sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: map[string]any{"no_lesson": "Six routine reviews."}})},
			}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three c rounds goal")
	if written := f.succeeded(t, leadStart, "written"); partThreeBNumber(written, "revision") != 1 {
		t.Fatalf("write_end_result returned %v, want revision 1.", written)
	}
	reply, err := f.work.AgreeEndResult(t.Context(), partThreeBKeyed(&webv1.AgreeEndResultRequest{
		ProjectId: project, Revision: 1, DropNumbers: []uint32{3},
	}))
	if err != nil {
		t.Fatal(err)
	}
	statements := reply.Msg.GetStage().GetEndResult().GetStatements()
	if len(statements) != 3 || statements[0].GetExclusion() || !statements[2].GetDroppedByOwner() || !statements[2].GetExclusion() {
		t.Fatalf("The owner decision returned %v.", statements)
	}
	f.release(t, leadStart, partThreeAAgreed)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")

	open := func(name, kind string, round int, mode string) string {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"sprint_id": sprintID, "kind": kind})
		opened := f.succeeded(t, leadStart, name)
		if partThreeBNumber(opened, "round") != uint32(round) || partThreeAText(opened, "mode") != mode {
			t.Fatalf("start_review_round %s returned %v, want round %d as %s.", name, opened, round, mode)
		}
		return partThreeAText(opened, "series_id")
	}
	closeRound := func(name, seriesID string, round int, state string) {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"series_id": seriesID, "round": round})
		if closed := f.succeeded(t, leadStart, name); partThreeAText(closed, "state") != state {
			t.Fatalf("close_review_round %s returned %v, want the state %s.", name, closed, state)
		}
	}
	move := func(name, phase string) {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"sprint_id": sprintID, "to_phase_id": phase})
	}
	isStart := func(kind linkv1.ReviewSeriesKind) func(*linkv1.CallToolRequest) bool {
		return func(request *linkv1.CallToolRequest) bool { return request.GetStartReviewRound().GetKind() == kind }
	}
	handoverGate := func() *webv1.GateState {
		t.Helper()
		moves := f.sprint(t, project, sprintID).GetNextMoves()
		index := slices.IndexFunc(moves, func(gate *webv1.GateState) bool {
			return gate.GetToPhaseId() == "handover" && gate.GetGate() == "review_closed"
		})
		if index < 0 {
			t.Fatalf("WatchSprints showed no move to 7 Hand over with the gate review_closed: %v", moves)
		}
		return moves[index]
	}

	plan := open("p1", "plan", 1, "full")
	reviews := passingReviewer{}
	reviews.pass(t, f, leadStart, sprintID, "p1", 1, true)
	reviewer, reviewerStart := reviews.id, reviews.start
	closeRound("p1-closed", plan, 1, "clean")
	f.writeArguments(t, leadStart, "p2-args", map[string]any{"sprint_id": sprintID, "kind": "plan", "scope_change": "Correct wording."})
	f.refusedWith(t, leadStart, lead, "p2", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN,
		isStart(linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN))

	// The sprint moves to 6 Review, where its product review runs.
	for _, step := range [][2]string{{"built", "build"}, {"verified", "verify"}, {"reviewed", "review"}} {
		move(step[0], step[1])
		if phase := partThreeAText(f.succeeded(t, leadStart, step[0]), "phase_id"); phase != step[1] {
			t.Fatalf("move_sprint to %s returned the phase %q.", step[1], phase)
		}
	}
	product := open("r1", "product", 1, "full")
	reviews.pass(t, f, leadStart, sprintID, "r1", 2, false)
	closeRound("r1-closed", product, 1, "clean")
	open("r2", "product", 2, "full")
	reviews.pass(t, f, leadStart, sprintID, "r2", 3, false)
	closeRound("r2-closed", product, 2, "clean")

	// LC1. Round 3 is a full review. Its reviewer's finding of risk 200 is a major, which stays
	// open after the round and holds the gate review_closed.
	open("r3", "product", 3, "full")
	f.writeArguments(t, leadStart, "r3-added-args", map[string]any{"sprint_id": sprintID,
		"tasks": []any{partThreeCReviewTask("correctness")}})
	first := partThreeATaskIDs(t, f.succeeded(t, leadStart, "r3-added"))["1.4"]
	f.waitThread(t, lead, "the lead's completed compaction", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_COMPACTED)) > 0
	})
	f.writeArguments(t, leadStart, "lead-scope-args", map[string]any{"task_id": first, "scope_after": 0})
	if scope := partThreeAText(f.succeeded(t, leadStart, "lead-scope"), "scope"); !strings.Contains(scope, "E3 (excluded by owner)") {
		t.Fatalf("After compaction the lead read %q.", scope)
	}
	f.writeArguments(t, leadStart, "r3-assigned-args", map[string]any{"task_id": first, "worker_id": reviewer})
	f.succeeded(t, leadStart, "r3-assigned")
	review := func(name, taskID string, finding map[string]any) {
		t.Helper()
		f.writeArguments(t, reviewerStart, name+"-args", map[string]any{"task_id": taskID, "outcome": "complete",
			"summary": "The review of " + name + ".", "verdict": "changes", "grade": 7, "findings": []any{finding}})
		if state := partThreeAText(f.succeeded(t, reviewerStart, name), "state"); state != "done" {
			t.Fatalf("The reviewer's finish_task %s returned the state %q, want done.", name, state)
		}
	}
	review("r3-found", first, partThreeCProductFinding("E1", 200, "The lexer drops the last token."))
	if task := partThreeALabel(f.tasks(t, project), "1.4"); task.GetSeriesId() != product || task.GetRound() != 3 {
		t.Fatalf("WatchTasks showed review task 1.4 in series %q round %d, want round 3 of the product review.",
			task.GetSeriesId(), task.GetRound())
	}
	closeRound("r3-closed", product, 3, "open")
	if finding := partThreeCFindingOf(partThreeCRound(f.series(t, project, product, "round 3 closed",
		func(*webv1.ReviewSeries) bool { return true }), 3), first, "E1"); finding.GetSettled() != webv1.FindingSeverity_FINDING_SEVERITY_MAJOR {
		t.Fatalf("WatchReviews settled the finding of risk 200 as %s, want a major.", finding.GetSettled())
	}
	if gate := handoverGate(); gate.GetMet() || gate.GetSentence() == "" {
		t.Fatalf("The gate review_closed was met with a major open in the product review: %v", gate)
	}
	move("early", "handover")
	f.refusedWith(t, leadStart, lead, "early", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetMoveSprint().GetToPhaseId() == "handover"
		})

	// LC1. With a major open, round 4 opens and looks only for blockers and majors. Its major leaves
	// round 5 waiting for the owner's approval.
	open("r4", "product", 4, "blockers_and_majors")
	assignReview := func(name, label, lens string) string {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-added-args", map[string]any{"sprint_id": sprintID,
			"tasks": []any{partThreeCReviewTask(lens)}})
		taskID := partThreeATaskIDs(t, f.succeeded(t, leadStart, name+"-added"))[label]
		f.writeArguments(t, leadStart, name+"-assigned-args", map[string]any{"task_id": taskID, "worker_id": reviewer})
		f.succeeded(t, leadStart, name+"-assigned")
		return taskID
	}
	second := assignReview("r4", "1.5", "errors")
	review("r4-found", second, partThreeCProductFinding("E2", 250, "The parser stops at the first error."))
	closeRound("r4-closed", product, 4, "waiting_for_approval")

	// LC1. Round 5 is refused until the owner approves it. The owner's approval reaches the lead, and
	// the round opens with the owner's approval.
	f.writeArguments(t, leadStart, "r5-refused-args", map[string]any{"sprint_id": sprintID, "kind": "product"})
	f.refusedWith(t, leadStart, lead, "r5-refused", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
		isStart(linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT))
	f.series(t, project, product, "the product review waiting for the owner", func(s *webv1.ReviewSeries) bool {
		return s.GetState() == webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL
	})
	f.approveRound(t, product, 5, true, "One more round for the errors.")
	f.noticeWith(t, lead, lead, "the lead's message about the approval", "approved round 5")
	open("r5", "product", 5, "blockers_and_majors")
	if round := partThreeCRound(f.series(t, project, product, "round 5 open", func(s *webv1.ReviewSeries) bool {
		return partThreeCRound(s, 5) != nil
	}), 5); !round.GetApprovedByOwner() {
		t.Fatal("WatchReviews did not show round 5 as approved by the owner.")
	}
	third := assignReview("r5", "1.6", "errors again")
	review("r5-found", third, partThreeCProductFinding("E1", 450, "The lexer still drops the last token."))
	closeRound("r5-closed", product, 5, "waiting_for_approval")
	if finding := partThreeCFindingOf(partThreeCRound(f.series(t, project, product, "round 5 closed",
		func(*webv1.ReviewSeries) bool { return true }), 5), third, "E1"); finding.GetSettled() != webv1.FindingSeverity_FINDING_SEVERITY_BLOCKER {
		t.Fatalf("WatchReviews settled the finding of risk 450 as %s, want a blocker.", finding.GetSettled())
	}

	// LC1. Round 6 waits as well. The owner tells the lead to stop reviewing and go on: the series
	// ends as accepted, the gate review_closed is met, and the lead moves the sprint to 7 Hand over.
	f.writeArguments(t, leadStart, "r6-refused-args", map[string]any{"sprint_id": sprintID, "kind": "product"})
	f.refusedWith(t, leadStart, lead, "r6-refused", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
		isStart(linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT))
	if accepted := f.approveRound(t, product, 6, false, "Go on with the work."); accepted.GetState() != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_ACCEPTED {
		t.Fatalf("The owner's stop left the product review %s, want accepted.", accepted.GetState())
	}
	f.noticeWith(t, lead, lead, "the lead's message about the accepted review", "as accepted")
	if gate := handoverGate(); !gate.GetMet() {
		t.Fatalf("The gate review_closed was not met after the owner accepted the product review: %s", gate.GetSentence())
	}
	move("handed", "handover")
	if phase := partThreeAText(f.succeeded(t, leadStart, "handed"), "phase_id"); phase != "handover" {
		t.Fatalf("move_sprint to 7 Hand over returned the phase %q.", phase)
	}
	accepted := f.series(t, project, product, "the accepted series", func(*webv1.ReviewSeries) bool { return true })
	if len(accepted.GetRounds()) != 5 || partThreeCRound(accepted, 3).GetMode() != webv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL ||
		partThreeCRound(accepted, 4).GetMode() != webv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_AND_MAJORS {
		t.Fatalf("WatchReviews showed %d rounds of the product review, want 5, with round 3 full and round 4 for blockers and majors.",
			len(accepted.GetRounds()))
	}

	// The six reviews owe one report, for which Studio asks when the reviewer stops. The list shows
	// that it covers each of them.
	if n := scalar[int](t, f.db, "SELECT count(*) FROM session_closings WHERE agent_id=$1", reviewer); n != 0 {
		t.Fatalf("Studio asked the reviewer %d times before its last review.", n)
	}
	f.idle(t, reviewer)
	f.writeArguments(t, leadStart, "stopped-args", map[string]any{"worker_id": reviewer})
	f.succeeded(t, leadStart, "stopped")
	f.succeeded(t, reviewerStart, "report")
	f.log.wait(t, sprintSixWait, "the reviewer to stop", reviewer, lifecycleStopped)
	listed, err := settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var covered [][]string
	for _, report := range listed.Msg.GetReports() {
		if report.GetAgentSubmitted() && report.GetAgentId() == reviewer {
			covered = append(covered, report.GetAssignments())
		}
	}
	want := []string{"1.1 Review: correctness", "1.2 Review: correctness", "1.3 Review: correctness", "1.4 Review: correctness", "1.5 Review: errors", "1.6 Review: errors again"}
	if len(covered) != 1 || !slices.Equal(covered[0], want) || len(listed.Msg.GetUnfiled()) != 0 {
		t.Fatalf("The reports of the reviewer cover %q, want one for %q. Missing: %v.", covered, want, listed.Msg.GetUnfiled())
	}
	if n := len(sprintSixCalls(f.journal(t, reviewerStart), "session/prompt")); n != 7 {
		t.Fatalf("The reviewer received %d messages, want six reviews and one request.", n)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM session_work w JOIN session_reports r ON r.id=w.closing_id WHERE w.agent_id=$1", reviewer); n != 6 {
		t.Fatalf("%d records of the reviews name their report, want 6.", n)
	}
}

// A passing round uses the same assignment path as a round with findings.
type passingReviewer struct{ id, start string }

func (r *passingReviewer) pass(t *testing.T, f *partThreeCFixture, leadStart, sprintID, name string, taskNumber int, checkScope bool) {
	t.Helper()
	f.writeArguments(t, leadStart, name+"-added-args", map[string]any{"sprint_id": sprintID,
		"tasks": []any{partThreeCReviewTask("correctness")}})
	task := partThreeATaskIDs(t, f.succeeded(t, leadStart, name+"-added"))[fmt.Sprintf("1.%d", taskNumber)]
	if r.id == "" {
		f.writeArguments(t, leadStart, name+"-worker-args", partThreeCStartReviewer(task))
		r.id = partThreeAText(f.succeeded(t, leadStart, name+"-worker"), "worker_id")
		r.start, _ = f.startAgentOf(t, r.id)
	} else {
		f.writeArguments(t, leadStart, name+"-worker-args", map[string]any{"task_id": task, "worker_id": r.id})
		f.succeeded(t, leadStart, name+"-worker")
	}
	if checkScope {
		f.writeArguments(t, r.start, "scope-args", map[string]any{"task_id": task, "scope_after": 0})
		if scope := partThreeAText(f.succeeded(t, r.start, "scope"), "scope"); !strings.Contains(scope, "E3 (excluded by owner)") {
			t.Fatalf("The new reviewer read %q.", scope)
		}
	}
	f.writeArguments(t, r.start, name+"-pass-args", map[string]any{"task_id": task, "outcome": "complete",
		"verdict": "pass", "summary": f.passedProduct(t, scalar[string](t, f.db, "SELECT project_id FROM sprints WHERE id = $1", sprintID), sprintID, "Reviewed the agreed behavior."), "grade": 9})
	f.succeeded(t, r.start, name+"-pass")
}
