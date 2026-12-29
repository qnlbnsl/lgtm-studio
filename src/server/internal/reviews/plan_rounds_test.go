package reviews

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestUpgradeExistingPlanRounds(t *testing.T) {
	t.Parallel()
	part := board.Migrations()
	before := fstest.MapFS{}
	files, err := fs.ReadDir(part.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() >= "0016_" {
			break
		}
		data, err := fs.ReadFile(part.Files, file.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[file.Name()] = &fstest.MapFile{Data: data}
	}
	// The plans of the fixture use today's code, which writes the columns of migrations 0028 and 0031.
	var columns []byte
	for _, name := range []string{"0028_extras_approval.sql", "0031_delivery_problem.sql"} {
		data, err := fs.ReadFile(part.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		columns = append(append(columns, data...), '\n')
	}
	for name, file := range before {
		if strings.HasPrefix(name, "0015_") {
			file.Data = append(append(file.Data, '\n'), columns...)
		}
	}
	f := newFixtureAt(t, store.Migrations{Part: part.Part, Files: before})
	f.plan()
	f.plan()
	f.write("The old reviews could not be created", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO review_series (id, project_id, sprint_id, kind, state)
SELECT 'plan' || number, project_id, id, 1, 1 FROM sprints
UNION ALL SELECT 'product', project_id, id, 2, 1 FROM sprints WHERE number = 1;
INSERT INTO review_rounds (series_id, number, mode, closed_at)
SELECT id, r, 1, transaction_timestamp() FROM review_series CROSS JOIN generate_series(1, 2) r;
INSERT INTO review_findings (id, series_id, round, number, review_task_id, statement, severity, text, settled)
VALUES ('a', 'plan1', 2, 1, 't1', 'E1', 2, 'A major.', 2), ('b', 'plan2', 2, 1, 't2', 'E2', 3, 'A blocker.', 3)`)
		return err
	})
	f.write("The columns that the upgrade adds could not be removed", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "ALTER TABLE project_stages DROP COLUMN agreed_by_extras; ALTER TABLE project_stages DROP COLUMN delivery_problem; ALTER TABLE end_result_statements DROP COLUMN scope")
		return err
	})
	if err := f.db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), part); err != nil {
		t.Fatal(err)
	}
	for id, state := range map[string]int32{"plan1": stateClean, "plan2": stateWaiting, "product": stateOpen} {
		s := f.series(id)
		if int32(s.GetState()) != state || s.GetRounds()[1].PlanBytes != nil {
			t.Errorf("The upgrade left %s in state %s with rounds %v.", id, s.GetState(), s.GetRounds())
		}
	}
}

func TestPlanApprovalRespectsEarlierWorkflowLimits(t *testing.T) {
	t.Parallel()
	for _, from := range []uint32{0, 1, 2, 3, 5} {
		settings := &webv1.WorkflowSettings{ApprovalFromRound: from}
		for round := 1; round <= 6; round++ {
			workflow := from != 0 && round >= int(from)
			if needsApproval(settings, kindPlan, round) != (workflow || round >= 3) {
				t.Errorf("Unexpected plan approval rule for round %d with approval from %d.", round, from)
			}
			if needsApproval(settings, kindProduct, round) != workflow {
				t.Errorf("Unexpected product approval rule for round %d with approval from %d.", round, from)
			}
		}
	}
}

func TestPlanRepeatGroupsKeepTheStrongestFindingOnOneStatement(t *testing.T) {
	t.Parallel()
	findings := []finding{
		{ID: "a", Statement: "E1", Settled: severityBlockr},
		{ID: "b", Statement: "E1", Settled: severityMajor},
		{ID: "c", Statement: "E2", Settled: severityMajor},
		{ID: "d", Settled: severityMinor},
		{ID: "e", Settled: severityMinor},
	}
	for _, ids := range [][]string{{"a", "c"}, {"b", "a"}, {"d", "e"}} {
		if _, err := checkRepeats(findings, []*linkv1.FindingGroup{{FindingIds: ids}}, 1); err == nil {
			t.Errorf("The unsafe repeat group %v was accepted.", ids)
		}
	}
	groups := []*linkv1.FindingGroup{{FindingIds: []string{"a", "b"}}}
	if repeats, err := checkRepeats(findings, groups, 1); err != nil || len(repeats) != 1 || repeats["b"] != "a" {
		t.Fatalf("The valid repeat group gave %v, %v.", repeats, err)
	}
}

func (f *fixture) updatePlan(sprintID, text, path string) {
	f.t.Helper()
	must(f, "update_sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateSprintResult, error) {
		return f.work.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: sprintID, Plan: &text, PlanPath: &path})
	})
}

func TestPlanFollowupsAndGrowth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	f.updatePlan(sprintID, "é", "")
	first := f.start(sprintID, planK)
	id := first.GetSeriesId()
	f.round(sprintID, []*linkv1.Finding{plan("E1", blocker), plan("E2", major)})
	f.close(id, 1)

	f.updatePlan(sprintID, "éé", "")
	second := f.start(sprintID, planK)
	if second.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY {
		t.Fatalf("Round 2 opened as %v, want blockers only.", second)
	}
	taskID := f.addReview(sprintID, reviewers[0])
	for _, finding := range []*linkv1.Finding{plan("E1", major), plan("E2", blocker), plan("", blocker)} {
		err := f.finish(reviewers[0], taskID, finding)
		var refusal *board.Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
			t.Fatalf("A follow-up with %v returned %v, want an invalid request.", finding, err)
		}
	}
	if err := f.finish(reviewers[0], taskID, plan("E1", blocker)); err != nil {
		t.Fatal(err)
	}
	if state := f.close(id, 2).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL {
		t.Fatalf("Round 2 closed as %s, want waiting for approval.", state)
	}

	// A fresh service must still enforce the owner's decision, even with a
	// scope note and a lead's explicit decision to exceed a usage guardrail.
	f.reviews = New(f.db, f.work)
	f.reviews.SetRoundLimit(func(context.Context, *store.Tx, string, linkv1.ReviewSeriesKind) (uint32, bool, error) {
		return 2, true, nil
	})
	sentence := refused(f, "round 3 without approval", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
		func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{
				SprintId: sprintID, Kind: planK, ScopeChange: proto.String("Rewrite the plan."), OverUsageGuardrail: true,
			})
		})
	if !strings.Contains(sentence, "owner's approval") {
		t.Fatalf("The owner gate returned %q.", sentence)
	}
	f.approveRound(id, 3)
	f.updatePlan(sprintID, "éé!", "")
	third := f.start(sprintID, planK)
	if third.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY {
		t.Fatalf("The approved round opened as %v, want blockers only.", third)
	}
	f.round(sprintID, nil)
	if state := f.close(id, 3).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN {
		t.Fatalf("The clean follow-up closed as %s.", state)
	}
	f.startRefused(sprintID, planK, proto.String("Reword the plan."), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, "round 4")
	f.updatePlan(sprintID, "Edited after review.", "")
	rounds := f.series(id).GetRounds()
	if len(rounds) != 3 || !rounds[2].GetApprovedByOwner() {
		t.Fatalf("The plan review history is %v.", rounds)
	}
	for i, opened := range []*linkv1.StartReviewRoundResult{first, second, third} {
		want := []uint32{2, 4, 5}[i]
		if opened.GetPlanBytes() != want || rounds[i].GetPlanBytes() != want || opened.PlanGrowthWarning == nil ||
			opened.GetPlanGrowthWarning() != (i == 2) || rounds[i].GetPlanGrowthWarning() != (i == 2) {
			t.Errorf("Round %d opened as %v and now reads %v.", i+1, opened, rounds[i])
		}
	}
}

func TestFilePlanSizeIsUnknown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	f.updatePlan(sprintID, "Summary.", "plans/sprint.md")
	first := f.start(sprintID, planK)
	id := first.GetSeriesId()
	f.round(sprintID, []*linkv1.Finding{plan("E1", blocker)})
	f.close(id, 1)
	f.updatePlan(sprintID, "A longer inline plan.", "")
	second := f.start(sprintID, planK)
	if first.PlanBytes != nil || first.PlanGrowthWarning != nil || second.PlanBytes == nil || second.GetPlanGrowthWarning() {
		t.Fatalf("The file plan and first inline plan opened as %v and %v.", first, second)
	}
	rounds := f.series(id).GetRounds()
	if rounds[0].PlanBytes != nil || rounds[0].GetPlanGrowthWarning() || rounds[1].GetPlanGrowthWarning() {
		t.Fatalf("The file plan supplied a measurement or a baseline in %v.", rounds)
	}
}

func TestAcceptedPlanCannotRestartThroughScopeChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	var id string
	for round := uint32(1); round <= 2; round++ {
		id = f.start(sprintID, planK).GetSeriesId()
		f.round(sprintID, []*linkv1.Finding{plan("E1", blocker)})
		f.close(id, round)
	}
	f.write("The owner could not end the review", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.approve(ctx, tx, &webv1.ApproveReviewRoundRequest{SeriesId: id, Round: 3, Approve: false})
		return err
	})
	f.startRefused(sprintID, planK, proto.String("Edit E1."), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, "an accepted plan")
}
