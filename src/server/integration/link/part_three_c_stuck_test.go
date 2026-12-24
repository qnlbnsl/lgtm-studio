package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks LC2 and LC3 of sprint C, and LC4 without the browser.
//
// LC2: three reviewers of round 1 of a plan review give statement E2 one blocker and one major,
// 12 points of 30, after the lead marked two findings as repeats. The round closes as stuck, and
// start_review_round is refused. Statement E3, with a major or a blocker in rounds 1, 2 and 3, is
// stuck as well.
//
// LC3: the owner changes the text of E2. The end result shows the new text and the earlier
// wording, the lead receives the decision, the next round opens, and the count of E2 starts again:
// its blockers in rounds 2 and 3 do not make it stuck, while E3's in rounds 1 to 3 do.
//
// LC4: WatchReviews shows the plan review's three rounds with their findings, points and
// outcomes, and WatchTasks each reviewer's grade and flags.
//
// The case starts a server, a runner, a lead and three reviewers, so it takes longer than 20
// seconds on a loaded host; it waits for no limit of the product.
func TestPartThreeCStuck(t *testing.T) {
	t.Parallel()
	const (
		oldWording = "The parser reads every statement."
		newWording = "The parser reads every statement and reports each error."
		plan       = "Write the lexer.\nWrite the parser."
	)
	f := newPartThreeCFixture(t)
	call := func(tool, result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: result + "-args"})
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "written", Arguments: map[string]any{
					"statements": []any{
						map[string]any{"text": "The lexer reads every token."},
						map[string]any{"text": oldWording},
						map[string]any{"text": "The printer keeps comments."},
					}}}),
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language.", "plan": plan}}),
				call("start_review_round", "round1"), call("add_tasks", "added1"),
				call("start_worker", "start-a"), call("start_worker", "start-b"), call("start_worker", "start-c"),
				call("close_review_round", "closed1"),
				call("start_review_round", "blocked1"),
				call("start_review_round", "round2"), call("add_tasks", "added2"), call("assign_task", "assigned2"),
				call("close_review_round", "closed2"), call("start_review_round", "unapproved3"),
				call("start_review_round", "round3"), call("add_tasks", "added3"), call("assign_task", "assigned3"),
				call("close_review_round", "closed3"),
				call("start_review_round", "blocked3"),
				sevenText("the lead ran the plan review"),
			}}
		case 1:
			// Reviewer A reviews round 1 on its start, and rounds 2 and 3 when the lead gives it their
			// review tasks.
			config.Turns = [][]sprintSevenAction{
				{call("finish_task", "a1"), sevenText("reviewer A reviewed round 1")},
				{call("finish_task", "a2"), sevenText("reviewer A reviewed round 2")},
				{call("finish_task", "a3"), sevenText("reviewer A reviewed round 3")},
			}
		case 2:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "b1"), sevenText("reviewer B reviewed round 1")}}
		case 3:
			config.Turns = [][]sprintSevenAction{{call("finish_task", "c1"), sevenText("reviewer C reviewed round 1")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three c stuck goal")
	if written := f.succeeded(t, leadStart, "written"); partThreeBNumber(written, "revision") != 1 {
		t.Fatalf("write_end_result returned %v, want revision 1.", written)
	}
	f.agreeRevision(t, project, leadStart, 1)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")

	open := func(name string, round int) string {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"sprint_id": sprintID, "kind": "plan"})
		opened := f.succeeded(t, leadStart, name)
		mode := "full"
		if round > 1 {
			mode = "blockers_only"
		}
		if partThreeBNumber(opened, "round") != uint32(round) || partThreeAText(opened, "mode") != mode ||
			partThreeBNumber(opened, "plan_bytes") != uint32(len(plan)) {
			t.Fatalf("start_review_round %s returned %v, want round %d as %s with %d bytes.", name, opened, round, mode, len(plan))
		}
		return partThreeAText(opened, "series_id")
	}
	addReviews := func(name string, lenses ...string) map[string]string {
		t.Helper()
		tasks := make([]any, 0, len(lenses))
		for _, lens := range lenses {
			tasks = append(tasks, partThreeCReviewTask(lens))
		}
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"sprint_id": sprintID, "tasks": tasks})
		return partThreeATaskIDs(t, f.succeeded(t, leadStart, name))
	}
	startReviewer := func(name, taskID string) (string, string) {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", partThreeCStartReviewer(taskID))
		worker := partThreeAText(f.succeeded(t, leadStart, name), "worker_id")
		startID, _ := f.startAgentOf(t, worker)
		return worker, startID
	}
	review := func(startID, name, taskID string, grade int, flags []any, findings ...any) {
		t.Helper()
		arguments := map[string]any{"task_id": taskID, "outcome": "complete", "summary": "The review " + name + ".",
			"verdict": "changes", "grade": grade, "findings": findings}
		if len(flags) > 0 {
			arguments["flags"] = flags
		}
		f.writeArguments(t, startID, name+"-args", arguments)
		if state := partThreeAText(f.succeeded(t, startID, name), "state"); state != "done" {
			t.Fatalf("The reviewer's finish_task %s returned the state %q, want done.", name, state)
		}
	}
	closeRound := func(name, seriesID string, round int, repeats []any) map[string]any {
		t.Helper()
		arguments := map[string]any{"series_id": seriesID, "round": round}
		if len(repeats) > 0 {
			arguments["repeats"] = repeats
		}
		f.writeArguments(t, leadStart, name+"-args", arguments)
		return f.succeeded(t, leadStart, name)
	}
	score := func(scores map[string]map[string]any, statement string) (uint32, uint32, bool) {
		entry := scores[statement]
		stuck, _ := entry["stuck"].(bool)
		return partThreeBNumber(entry, "points"), partThreeBNumber(entry, "share_percent"), stuck
	}
	isPlanStart := func(request *linkv1.CallToolRequest) bool {
		return request.GetStartReviewRound().GetKind() == linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN
	}

	// LC2. Round 1 of the plan review has three reviewers, each with a lens of its own.
	series := open("round1", 1)
	first := addReviews("added1", "correctness", "errors", "scope")
	reviewerA, startA := startReviewer("start-a", first["1.1"])
	_, startB := startReviewer("start-b", first["1.2"])
	_, startC := startReviewer("start-c", first["1.3"])
	review(startA, "a1", first["1.1"], 4, []any{"unverified_claim"},
		partThreeCPlanFinding("E2", "blocker", "The plan has no step for errors."),
		partThreeCPlanFinding("E1", "blocker", "The plan splits no token types."))
	review(startB, "b1", first["1.2"], 6, nil,
		partThreeCPlanFinding("E2", "major", "The parser's errors stop the run."),
		partThreeCPlanFinding("E3", "blocker", "The plan never names comments."))
	review(startC, "c1", first["1.3"], 7, []any{"scope_creep"},
		partThreeCPlanFinding("E2", "major", "Errors end the parse."))

	// LC2. The lead marks reviewer C's finding as a repeat of reviewer B's. The round has 30 points,
	// and E2 has 12 of them, 40%, so it is stuck. E1 and E3 have 9 points each, which is not enough.
	roundOne := partThreeCRound(f.series(t, project, series, "the five findings of round 1", func(s *webv1.ReviewSeries) bool {
		return len(partThreeCRound(s, 1).GetFindings()) == 5
	}), 1)
	kept, repeat := partThreeCFindingOf(roundOne, first["1.2"], "E2"), partThreeCFindingOf(roundOne, first["1.3"], "E2")
	if kept == nil || repeat == nil {
		t.Fatal("WatchReviews did not show the findings of reviewers B and C on E2.")
	}
	closed := closeRound("closed1", series, 1, []any{map[string]any{"finding_ids": []any{kept.GetId(), repeat.GetId()}}})
	scores := partThreeCScores(closed)
	points, share, stuck := score(scores, "E2")
	onE1, _, stuckE1 := score(scores, "E1")
	onE3, _, stuckE3 := score(scores, "E3")
	if partThreeAText(closed, "state") != "stuck" || points != 12 || share != 40 || !stuck ||
		onE1 != 9 || stuckE1 || onE3 != 9 || stuckE3 {
		t.Fatalf("close_review_round of round 1 returned %v, want the state stuck, E2 stuck at 12 points and 40%%, "+
			"and E1 and E3 at 9 points and not stuck.", closed)
	}
	f.writeArguments(t, leadStart, "blocked1-args", map[string]any{"sprint_id": sprintID, "kind": "plan"})
	f.refusedWith(t, leadStart, lead, "blocked1", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STATEMENT_STUCK, isPlanStart)
	stuckSeries := f.series(t, project, series, "the plan review stuck on E2", func(s *webv1.ReviewSeries) bool {
		return s.GetState() == webv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK
	})
	if entry := partThreeCStuck(stuckSeries, "E2", 1); entry == nil || entry.GetText() != oldWording ||
		!strings.Contains(entry.GetReason(), "12 points") || entry.Decision != nil {
		t.Fatalf("WatchReviews did not show E2 stuck in round 1 with its text and points: %v", stuckSeries.GetStuck())
	}
	if len(stuckSeries.GetStuck()) != 1 {
		t.Fatalf("WatchReviews showed %d stuck statements after round 1, want only E2.", len(stuckSeries.GetStuck()))
	}

	// LC3. The owner changes the text of E2. The end result shows the new text with the earlier
	// wording, and the lead receives the decision.
	decided, err := f.work.DecideStatement(t.Context(), partThreeBKeyed(&webv1.DecideStatementRequest{SeriesId: series,
		Statement: "E2", Decision: webv1.StatementDecision_STATEMENT_DECISION_CHANGE, Text: new(newWording),
		Note: "Errors are reported, not fatal."}))
	if err != nil {
		t.Fatalf("The owner's change of E2 was refused (%s).", connect.CodeOf(err))
	}
	if entry := partThreeCStuck(decided.Msg.GetSeries(), "E2", 1); entry.GetDecision() != webv1.StatementDecision_STATEMENT_DECISION_CHANGE ||
		entry.GetNewText() != newWording {
		t.Fatalf("DecideStatement returned the entry %v, want E2 changed to the new text.", entry)
	}
	second := partThreeBStatement(f.stage(t, project).GetEndResult(), 2)
	if second.GetText() != newWording || !slices.ContainsFunc(second.GetEarlier(), func(earlier *webv1.EarlierWording) bool {
		return earlier.GetText() == oldWording
	}) {
		t.Fatalf("WatchProjectStages showed statement 2 as %v, want the new text with the earlier wording.", second)
	}
	f.noticeWith(t, lead, lead, "the lead's message about the decision", "E2", newWording, "Errors are reported, not fatal.",
		"The count of E2 starts again.")

	// LC3. Reviewer A verifies the blockers on E2 and E3 in rounds 2 and 3.
	if again := open("round2", 2); again != series {
		t.Fatalf("Round 2 opened in the series %s, want %s.", again, series)
	}
	assign := func(name, taskID string) {
		t.Helper()
		f.writeArguments(t, leadStart, name+"-args", map[string]any{"task_id": taskID, "worker_id": reviewerA})
		f.succeeded(t, leadStart, name)
	}
	secondTask := addReviews("added2", "errors again")["1.4"]
	assign("assigned2", secondTask)
	review(startA, "a2", secondTask, 8, nil,
		partThreeCPlanFinding("E2", "blocker", "Error reports have no position."),
		partThreeCPlanFinding("E3", "blocker", "Comments still have no step."))
	if state := partThreeAText(closeRound("closed2", series, 2, nil), "state"); state != "waiting_for_approval" {
		t.Fatalf("Round 2 closed as %q, want waiting for approval.", state)
	}
	f.writeArguments(t, leadStart, "unapproved3-args", map[string]any{"sprint_id": sprintID, "kind": "plan", "scope_change": "Reword E2."})
	f.refusedWith(t, leadStart, lead, "unapproved3", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, isPlanStart)
	f.approveRound(t, series, 3, true, "Check the remaining blockers.")
	open("round3", 3)
	thirdTask := addReviews("added3", "last pass")["1.5"]
	assign("assigned3", thirdTask)
	review(startA, "a3", thirdTask, 8, nil,
		partThreeCPlanFinding("E2", "blocker", "Error reports still have no position."),
		partThreeCPlanFinding("E3", "blocker", "Comments still have no step."))

	// LC2. E3 has a major or a blocker in rounds 1, 2 and 3, so it is stuck. LC3: the count of E2
	// started again after the owner's decision, so its blockers in rounds 2 and 3 leave it free.
	closed = closeRound("closed3", series, 3, nil)
	scores = partThreeCScores(closed)
	_, _, stuckE2 := score(scores, "E2")
	_, _, stuckE3 = score(scores, "E3")
	if partThreeAText(closed, "state") != "stuck" || !stuckE3 || stuckE2 {
		t.Fatalf("close_review_round of round 3 returned %v, want E3 stuck and E2 free.", closed)
	}
	f.writeArguments(t, leadStart, "blocked3-args", map[string]any{"sprint_id": sprintID, "kind": "plan"})
	f.refusedWith(t, leadStart, lead, "blocked3", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STATEMENT_STUCK, isPlanStart)

	// LC4. WatchReviews shows the plan review's three rounds, their findings with the settled
	// severities and the repeat, the points of each statement, and both stuck statements.
	final := f.series(t, project, series, "round 3 closed as stuck", func(s *webv1.ReviewSeries) bool {
		return partThreeCStuck(s, "E3", 3) != nil
	})
	if final.GetKind() != webv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN || final.GetSprintId() != sprintID ||
		len(final.GetRounds()) != 3 {
		t.Fatalf("WatchReviews showed a series of kind %s with %d rounds, want the plan review with 3.",
			final.GetKind(), len(final.GetRounds()))
	}
	for number, findings := range map[uint32]int{1: 5, 2: 2, 3: 2} {
		round := partThreeCRound(final, number)
		mode := webv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL
		if number > 1 {
			mode = webv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY
		}
		if round.GetMode() != mode || round.ClosedAt == nil || round.GetApprovedByOwner() != (number == 3) ||
			round.GetPlanBytes() != uint32(len(plan)) || len(round.GetFindings()) != findings {
			t.Fatalf("WatchReviews showed round %d as %v, want %s with %d findings and only round 3 approved.", number, round, mode, findings)
		}
	}
	roundOne = partThreeCRound(final, 1)
	if partThreeCFindingOf(roundOne, first["1.3"], "E2").GetRepeatsFindingId() != kept.GetId() ||
		partThreeCFindingOf(roundOne, first["1.1"], "E2").GetSettled() != webv1.FindingSeverity_FINDING_SEVERITY_BLOCKER ||
		partThreeCFindingOf(roundOne, first["1.2"], "E2").GetSettled() != webv1.FindingSeverity_FINDING_SEVERITY_MAJOR {
		t.Fatal("WatchReviews did not show round 1's findings on E2 with their severities and the repeat.")
	}
	if e2 := partThreeCScore(roundOne, "E2"); e2.GetPoints() != 12 || e2.GetSharePercent() != 40 || !e2.GetStuck() {
		t.Fatalf("WatchReviews showed E2's score of round 1 as %v, want 12 points, 40%% and stuck.", e2)
	}
	if e2 := partThreeCScore(partThreeCRound(final, 3), "E2"); e2.GetPoints() != 9 || e2.GetStuck() {
		t.Fatalf("WatchReviews showed E2's score of round 3 as %v, want 9 points and not stuck.", e2)
	}
	if entry := partThreeCStuck(final, "E3", 3); entry.GetText() != "The printer keeps comments." ||
		!strings.Contains(entry.GetReason(), "1, 2 and 3") || entry.Decision != nil {
		t.Fatalf("WatchReviews showed E3's stuck entry as %v, want its text and the rounds 1, 2 and 3.", entry)
	}
	if entry := partThreeCStuck(final, "E2", 1); entry.GetDecision() != webv1.StatementDecision_STATEMENT_DECISION_CHANGE {
		t.Fatalf("WatchReviews lost the owner's decision about E2: %v", entry)
	}

	// LC4. Each reviewer's task shows its round, grade and flags.
	tasks := f.tasks(t, project)
	for label, want := range map[string]struct {
		round uint32
		grade uint32
		flags []webv1.LedgerFlag
	}{
		"1.1": {1, 4, []webv1.LedgerFlag{webv1.LedgerFlag_LEDGER_FLAG_UNVERIFIED_CLAIM}},
		"1.2": {1, 6, nil},
		"1.3": {1, 7, []webv1.LedgerFlag{webv1.LedgerFlag_LEDGER_FLAG_SCOPE_CREEP}},
		"1.4": {2, 8, nil},
		"1.5": {3, 8, nil},
	} {
		task := partThreeALabel(tasks, label)
		if task.GetSeriesId() != series || task.GetRound() != want.round || task.GetGrade() != want.grade ||
			!slices.Equal(task.GetFlags(), want.flags) || task.GetState() != webv1.TaskState_TASK_STATE_DONE {
			t.Fatalf("WatchTasks showed review task %s in round %d with grade %d and flags %v (%s), want round %d, "+
				"grade %d and flags %v, done.", label, task.GetRound(), task.GetGrade(), task.GetFlags(), task.GetState(),
				want.round, want.grade, want.flags)
		}
	}
}
