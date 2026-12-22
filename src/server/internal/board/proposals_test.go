package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func addition(text string) *linkv1.StatementSpec {
	return &linkv1.StatementSpec{Text: text, Proposed: true, FailurePrevented: "An unchecked export.",
		OwnerWork: "Approve each export.", CanDefer: new(true)}
}

func (f *fixture) decideProposals(revision uint32, accept, drop []uint32) error {
	return f.ownerEndResult("agree", func(ctx context.Context, tx *store.Tx) (string, error) {
		return "p1", f.board.agreeEndResult(ctx, tx, &webv1.AgreeEndResultRequest{
			ProjectId: "p1", Revision: revision, AcceptNumbers: accept, DropNumbers: drop,
		})
	})
}

func TestProposalRequiresRationale(t *testing.T) {
	t.Parallel()
	for _, edit := range []func(*linkv1.StatementSpec){
		func(s *linkv1.StatementSpec) { s.CanDefer = nil },
		func(s *linkv1.StatementSpec) { s.Exclusion = true },
		func(s *linkv1.StatementSpec) { s.OwnerWork = " " },
		func(s *linkv1.StatementSpec) { s.FailurePrevented = strings.Repeat("x", 513) },
	} {
		s := addition("An approval.")
		edit(s)
		if err := checkEndResultWrite(&linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{s}}); err == nil {
			t.Fatalf("Accepted an invalid proposal %v", s)
		}
	}
}

func TestProposalDecisionSurvivesReopenAndFreshReviewer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
		{Text: "Export reports."}, addition("Add another approval."), addition("Archive reports."),
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		revision     uint32
		accept, drop []uint32
	}{
		{0, []uint32{3}, []uint32{2}}, {1, nil, nil}, {1, []uint32{3}, nil},
		{1, []uint32{2}, []uint32{2}}, {1, []uint32{3, 3}, []uint32{2}},
		{1, []uint32{1, 3}, []uint32{2}}, {1, []uint32{3}, []uint32{100}},
	} {
		if err := f.decideProposals(bad.revision, bad.accept, bad.drop); err == nil {
			t.Fatalf("Accepted %+v", bad)
		}
	}
	draft := f.stage("p1").GetEndResult()
	if draft.Agreed || !draft.Statements[1].Pending || !draft.Statements[2].Pending {
		t.Fatal(draft)
	}
	if err := f.decideProposals(1, []uint32{3}, []uint32{2}); err != nil {
		t.Fatal(err)
	}
	result := f.stage("p1").GetEndResult()
	one, two, three := result.Statements[0], result.Statements[1], result.Statements[2]
	if !result.Agreed || one.Proposed || one.Exclusion || !two.Exclusion || !two.DroppedByOwner ||
		!two.Proposed || two.Pending || three.Pending || three.Exclusion || !three.Proposed ||
		!two.GetCanDefer() || two.OwnerWork == "" || two.FailurePrevented == "" {
		t.Fatal(result)
	}
	if !strings.Contains(f.lastTold(), "E2") {
		t.Fatal(f.lastTold())
	}
	sprint := f.plan(lead, "Export").GetSprintId()
	task := build("Review the plan", nil)
	task.Kind = linkv1.TaskKind_TASK_KIND_REVIEW
	id := f.add(sprint, task)[0].GetTaskId()
	f.write("Check the durable decision", func(ctx context.Context, tx *store.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM proposal_decisions WHERE project_id = 'p1' AND revision = 1").Scan(&n); err != nil {
			return err
		}
		if n != 2 {
			t.Fatal(n)
		}
		brief, err := Brief(ctx, tx, id)
		if err != nil {
			return err
		}
		if !strings.Contains(brief, "E2 (excluded by owner)") {
			t.Fatal(brief)
		}
		// Reconstruct the service with no lead conversation or client state.
		page, err := new(Board).ReadTask(ctx, tx, builder1, &linkv1.ReadTaskRequest{TaskId: id, ScopeAfter: new(uint32)})
		if err != nil {
			return err
		}
		for _, line := range []string{"E1 (requested)", "E2 (excluded by owner)", "Add another approval.", "E3 (approved proposal)"} {
			if !strings.Contains(page.GetScope(), line) {
				t.Fatal(page)
			}
		}
		_, err = f.board.ReadTask(ctx, tx, "lead-2", &linkv1.ReadTaskRequest{TaskId: id, ScopeAfter: new(uint32)})
		if err == nil {
			t.Fatal("Another project read the decisions.")
		}
		// Simulate the handoff in the board fixture. No local transcript
		// or client files are available on the second machine.
		if _, err := tx.Exec(ctx, "UPDATE projects SET machine_id = 'm2' WHERE id = 'p1'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET machine_id = 'm2' WHERE id = $1", lead); err != nil {
			return err
		}
		moved, err := new(Board).ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: id, ScopeAfter: new(uint32)})
		if err != nil || moved.GetScope() != page.GetScope() {
			t.Fatalf("The lead on the second client read %v, %v", moved, err)
		}
		return f.board.reopenEndResult(ctx, tx, "p1")
	})
	for _, req := range []*linkv1.WriteEndResultRequest{
		{RemoveNumbers: []uint32{2}}, {Statements: []*linkv1.StatementSpec{numbered(2, "Restore it.")}},
		{Statements: []*linkv1.StatementSpec{numbered(3, "Claim the owner requested this.")}},
		{Statements: []*linkv1.StatementSpec{{Text: "Add another approval."}}},
		{RemoveNumbers: []uint32{3}, Statements: []*linkv1.StatementSpec{{Text: "  ARCHIVE reports."}}},
	} {
		if _, err := f.writeEndResult(lead, req); err == nil {
			t.Fatal(req)
		}
	}
	if f.stage("p1").EndResult.Revision != 1 {
		t.Fatal("A refused write changed the revision.")
	}
}

func TestProposalAfterAgreementNeedsFreshDecision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Baseline").GetSprintId()
	_, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
		addition("Require approval."), addition("Add a warning."),
	}})
	if err != nil {
		t.Fatal(err)
	}
	stage := f.stage("p1")
	if !stage.EndResult.Agreed || stage.EndResult.GetAgreedRevision() != 0 || stage.EndResult.Revision != 1 ||
		!stage.EndResult.Statements[0].Pending {
		t.Fatal(stage)
	}
	link := func(number uint32) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateSprintResult, error) {
			return f.board.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: sprint,
				Statements: &linkv1.StatementNumbers{Numbers: []uint32{number}}})
		})
		return err
	}
	if link(1) == nil || link(2) == nil {
		t.Fatal("Pending additions entered a sprint.")
	}
	if err := f.decideProposals(1, []uint32{2}, []uint32{1}); err != nil {
		t.Fatal(err)
	}
	if link(1) == nil {
		t.Fatal("A dropped addition entered a sprint.")
	}
	if link(2) == nil {
		t.Fatal("The sprint took new scope without a screen decision.")
	}
	if f.stage("p1").PhaseId != stage.PhaseId {
		t.Fatal("A second agreement moved the project.")
	}
	refused(f, "Screen decision needed after accepting additions", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
		func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
			return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "New", Goal: "Check screens."})
		})
	f.write("Record the new screen decision", func(ctx context.Context, tx *store.Tx) error {
		return f.recordNoScreenChanges(ctx, tx, "p1")
	})
	if err := link(2); err != nil {
		t.Fatal(err)
	}
	f.write("Reopen", func(ctx context.Context, tx *store.Tx) error {
		return f.board.reopenEndResult(ctx, tx, "p1")
	})
	edit := addition("Add two warnings.")
	edit.Number = new(uint32(2))
	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{edit}}); err == nil {
		t.Fatal("An edit put a pending proposal into an existing sprint.")
	}
}

func TestProposalScopePages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	req := &linkv1.WriteEndResultRequest{}
	for n := 1; n <= 40; n++ {
		req.Statements = append(req.Statements, addition(fmt.Sprintf("Approval %d", n)))
	}
	if _, err := f.writeEndResult(lead, req); err != nil {
		t.Fatal(err)
	}
	f.write("Read every page", func(ctx context.Context, tx *store.Tx) error {
		first, err := scopePage(ctx, tx, "p1", 0)
		if err != nil {
			return err
		}
		if first.GetNextScopeAfter() != 32 || strings.Count(first.GetScope(), "\n") != 32 {
			t.Fatal(first)
		}
		last, err := scopePage(ctx, tx, "p1", first.GetNextScopeAfter())
		if err != nil {
			return err
		}
		if last.NextScopeAfter != nil || !strings.HasPrefix(last.GetScope(), "E33 ") || strings.Count(last.GetScope(), "\n") != 8 {
			t.Fatal(last)
		}
		empty, err := scopePage(ctx, tx, "p1", ^uint32(0))
		if err == nil && (empty.NextScopeAfter != nil || empty.GetScope() != "") {
			t.Fatal(empty)
		}
		return err
	})
}
