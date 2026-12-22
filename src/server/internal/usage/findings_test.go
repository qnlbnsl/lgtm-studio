package usage

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// newFindingsFixture migrates the parts that the findings read beside Usage: the Board's review
// rounds and tasks, over the real Projects and Agents tables.
func newFindingsFixture(t *testing.T) *usageFixture {
	t.Helper()
	db := migrated.NewStore(t, "usage_findings", machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), Migrations(), workflow.Migrations(), board.Migrations())
	f := &usageFixture{db: db, service: NewService(db, nil, nil, t.Context()), machine: newID(t)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id)
VALUES ($1, $2, 'host', 'Workbench', 'approved', 1, 'token')`, f.machine, make([]byte, 32))
		return err
	})
	return f
}

// reviewSeries is a review series of one sprint with one reviewer.
type reviewSeries struct {
	id, sprint, reviewer string
	project              ledgerAgent
	opened               time.Time
	rounds               int
}

// seedSeries stores a sprint of the project, a review series of the kind, and a reviewer that
// finished the series' review task.
func (f *usageFixture) seedSeries(t *testing.T, project ledgerAgent, number, kind int, opened time.Time) *reviewSeries {
	t.Helper()
	s := &reviewSeries{id: newID(t), sprint: newID(t), reviewer: newID(t), project: project, opened: opened}
	task := newID(t)
	f.writeTable(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan,
    workflow_sha256)
VALUES ($1, $2, $3, $4, 'Sprint', 'goal', 1, 'build', 1, $5, '{}', 'plan', $6)`,
			s.sprint, project.project, project.repository, number, int64(number), make([]byte, 32)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO review_series (id, project_id, sprint_id, kind, state) VALUES ($1, $2, $3, $4, 1)",
			s.id, project.project, s.sprint, kind); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id, active_turn,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, role, started_by_agent_id, task)
VALUES ($1, $2, $3, $4, 'codex', 3, 'working', $5, $6, 1, 1, false, 1, 1, 1, 'reviewer', $7, 'Review the plan.')`,
			s.reviewer, project.project, f.machine, "Reviewer of sprint "+strconv.Itoa(number), newID(t), newID(t),
			project.agent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text) VALUES ($1, 1, 1, now(), 1, 'user', 'review')`,
			s.reviewer); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO review_rounds (series_id, number, mode, opened_at) VALUES ($1, 1, 1, $2)", s.id, opened)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity,
    state, outcome, added_by_owner, series_id, round, completed_by_agent_id)
VALUES ($1, $2, $3, 1, 'Review', 'Review the plan.', 3, '{}', '{}', '', 1, 'done', 1, false, $4, 1, $5)`,
			task, project.project, s.sprint, s.id, s.reviewer)
		if err != nil {
			return err
		}
		// The lead added the task, so the lead's agent is in the task's events.
		_, err = tx.Exec(ctx, "INSERT INTO task_events (task_id, number, kind, agent_id, by_owner) VALUES ($1, 1, 1, $2, false)",
			task, project.agent)
		return err
	})
	return s
}

// writeTable runs a write and names the table rule that refused it.
func (f *usageFixture) writeTable(t *testing.T, op func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := f.db.Write(t.Context(), op); err != nil {
		var dbErr *store.Error
		errors.As(err, &dbErr)
		t.Fatalf("The write failed: %v (state %q, constraint %q)", err, dbErr.SQLState, dbErr.Constraint)
	}
}

// closeRound closes the newest round, records it as the Reviews part does, and opens the next.
func (f *usageFixture) closeRound(t *testing.T, s *reviewSeries) {
	t.Helper()
	s.rounds++
	at := s.opened.Add(time.Duration(s.rounds) * time.Hour)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE review_rounds SET closed_at = $3 WHERE series_id = $1 AND number = $2", s.id, s.rounds, at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO review_rounds (series_id, number, mode, opened_at) VALUES ($1, $2, 2, $3)",
			s.id, s.rounds+1, at); err != nil {
			return err
		}
		return RecordReviewRound(ctx, tx, s.id)
	})
}

// recordTurn stores a recorded turn of an agent, as the ledger does.
func (f *usageFixture) recordTurn(t *testing.T, project ledgerAgent, agentID string, turn int64, tokens int64, at time.Time) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO usage_turns (agent_id, start_id, turn, machine_id, harness, project_id, repository_id, account_key, stage_key,
    recorded_at, price_version, has_counts, tokens, priced_tokens)
VALUES ($1, 'start', $2, $3, 'codex', $4, $5, 'slot', 'build', $6, 'test', true, $7, 0)`,
			agentID, turn, f.machine, project.project, project.repository, at, tokens)
		return err
	})
}

func (f *usageFixture) findings(t *testing.T, handled bool, size uint32, token string) *webv1.ListUsageFindingsResponse {
	t.Helper()
	response, err := f.service.ListUsageFindings(t.Context(), connect.NewRequest(&webv1.ListUsageFindingsRequest{
		Handled: handled, PageSize: size, PageToken: token,
	}))
	if err != nil {
		t.Fatalf("ListUsageFindings failed: %v", err)
	}
	return response.Msg
}

func (f *usageFixture) act(t *testing.T, key, id string, action webv1.UsageFindingAction, scope webv1.UsageGuardrailScope) (*webv1.UsageFinding, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.ActOnUsageFindingRequest{FindingId: id, Action: action, Scope: scope})
	req.Header().Set(store.RequestKeyHeader, key)
	response, err := f.service.ActOnUsageFinding(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return response.Msg.GetFinding(), nil
}

func (f *usageFixture) mustAct(t *testing.T, id string, action webv1.UsageFindingAction, scope webv1.UsageGuardrailScope) *webv1.UsageFinding {
	t.Helper()
	finding, err := f.act(t, newID(t), id, action, scope)
	if err != nil {
		t.Fatalf("The action %s on the finding failed: %v", action, err)
	}
	return finding
}

func (f *usageFixture) limit(t *testing.T, repositoryID, step string) (uint32, bool) {
	t.Helper()
	var limit uint32
	var found bool
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		limit, found, err = ReviewRoundLimit(ctx, tx, repositoryID, step)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return limit, found
}

func code(err error) connect.Code {
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return connectErr.Code()
	}
	return connect.CodeUnknown
}

// TestUsageFindings records the finding of a plan review at its third completed round, opens its
// breakdown, updates its evidence at the fourth round, and lists, dismisses, reopens and applies
// it for one repository and for all repositories.
func TestUsageFindings(t *testing.T) {
	t.Parallel()
	f := newFindingsFixture(t)
	alpha := f.seedAgent(t, "claude", "Alpha")
	beta := f.seedAgent(t, "claude", "Beta")
	opened := time.Now().Add(-6 * time.Hour).UTC().Truncate(time.Second)
	plan := f.seedSeries(t, alpha, 3, 1, opened)

	// The reviewer's turns during the rounds are the evidence. A turn before the first round, the
	// lead's turn, and a turn of another project are not.
	f.recordTurn(t, alpha, plan.reviewer, 1, 100, opened.Add(10*time.Minute))
	f.recordTurn(t, alpha, plan.reviewer, 2, 200, opened.Add(70*time.Minute))
	f.recordTurn(t, alpha, plan.reviewer, 3, 300, opened.Add(130*time.Minute))
	f.recordTurn(t, alpha, plan.reviewer, 9, 5000, opened.Add(-time.Hour))
	f.recordTurn(t, alpha, alpha.agent, 1, 1000, opened.Add(20*time.Minute))
	f.recordTurn(t, beta, beta.agent, 1, 7000, opened.Add(30*time.Minute))

	f.closeRound(t, plan)
	f.closeRound(t, plan)
	if open := f.findings(t, false, 0, ""); len(open.GetFindings()) != 0 {
		t.Fatalf("Two completed rounds recorded %d findings, want none.", len(open.GetFindings()))
	}
	f.closeRound(t, plan)
	open := f.findings(t, false, 0, "")
	if len(open.GetFindings()) != 1 {
		t.Fatalf("Three completed rounds recorded %d findings, want one.", len(open.GetFindings()))
	}
	finding := open.GetFindings()[0]
	want := &webv1.UsageFinding{
		Id: finding.GetId(), RepositoryId: alpha.repository, ProjectId: alpha.project, StageKey: "build",
		CompletedReviewRounds: 3, State: webv1.UsageFindingState_USAGE_FINDING_STATE_OPEN,
		Guardrail: &webv1.UsageGuardrail{WorkflowStepKey: ReviewStepPlan, MaxAutomatedReviewRounds: 2},
		Amount:    &webv1.UsageAmount{Tokens: 600},
		Title:     finding.GetTitle(), Cause: finding.GetCause(), From: finding.GetFrom(), Until: finding.GetUntil(),
	}
	if !proto.Equal(finding, want) || finding.GetTitle() == "" || finding.GetCause() == "" {
		t.Fatalf("The finding is %v, want %v with a title and a cause.", finding, want)
	}
	if !finding.GetFrom().AsTime().Equal(opened) || !finding.GetUntil().AsTime().After(opened.Add(130*time.Minute)) {
		t.Errorf("The finding's interval is %v to %v; it must start at the first round and hold every measured turn.",
			finding.GetFrom().AsTime(), finding.GetUntil().AsTime())
	}

	// The drill-down of the finding shows the same tokens by its project and stage filter.
	breakdown := f.usage(t, &webv1.GetUsageRequest{
		From: finding.GetFrom(), Until: finding.GetUntil(), FindingId: proto.String(finding.GetId()),
		GroupBy: webv1.UsageDimension_USAGE_DIMENSION_AGENT,
		Filters: []*webv1.UsageFilter{
			{Dimension: webv1.UsageDimension_USAGE_DIMENSION_PROJECT, Key: finding.GetProjectId()},
			{Dimension: webv1.UsageDimension_USAGE_DIMENSION_STAGE, Key: finding.GetStageKey()},
		},
	})
	if breakdown.GetParentTotal().GetTokens() != 600 || len(breakdown.GetGroups()) != 1 ||
		breakdown.GetGroups()[0].GetKey() != plan.reviewer || breakdown.GetGroups()[0].GetAmount().GetTokens() != 600 {
		t.Errorf("The finding's breakdown is %v, want the reviewer's 600 tokens.", breakdown)
	}
	if _, err := f.service.GetUsage(t.Context(), connect.NewRequest(&webv1.GetUsageRequest{
		From: finding.GetFrom(), Until: finding.GetUntil(), FindingId: proto.String("missing"),
	})); code(err) != connect.CodeNotFound {
		t.Errorf("A drill-down of an unknown finding returned %v, want not found.", err)
	}

	// A later completion updates the same finding's evidence.
	f.recordTurn(t, alpha, plan.reviewer, 4, 400, opened.Add(190*time.Minute))
	f.closeRound(t, plan)
	open = f.findings(t, false, 0, "")
	if len(open.GetFindings()) != 1 || open.GetFindings()[0].GetId() != finding.GetId() ||
		open.GetFindings()[0].GetCompletedReviewRounds() != 4 || open.GetFindings()[0].GetAmount().GetTokens() != 1000 {
		t.Fatalf("After the fourth round the open findings are %v, want the same finding with 4 rounds and 1,000 tokens.", open)
	}

	// Dismissal moves the finding to the handled list, and reopening returns it.
	if got := f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, 0); got.GetState() != webv1.UsageFindingState_USAGE_FINDING_STATE_DISMISSED {
		t.Errorf("The dismissed finding is in the state %s.", got.GetState())
	}
	if open := f.findings(t, false, 0, ""); len(open.GetFindings()) != 0 {
		t.Error("The dismissed finding is still open.")
	}
	if handled := f.findings(t, true, 0, ""); len(handled.GetFindings()) != 1 || handled.GetFindings()[0].GetId() != finding.GetId() {
		t.Errorf("The handled findings are %v, want the dismissed one.", handled)
	}
	if _, found := f.limit(t, alpha.repository, ReviewStepPlan); found {
		t.Error("Dismissal installed a rule.")
	}
	if _, err := f.act(t, newID(t), finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY,
		webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("Applying a dismissed finding returned %v, want failed precondition.", err)
	}
	reopenKey := newID(t)
	for range 2 {
		got, err := f.act(t, reopenKey, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_REOPEN, 0)
		if err != nil || got.GetState() != webv1.UsageFindingState_USAGE_FINDING_STATE_OPEN {
			t.Fatalf("Reopening returned %v and %v, want the open finding.", got, err)
		}
	}
	if _, err := f.act(t, reopenKey, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, 0); code(err) != connect.CodeAlreadyExists {
		t.Errorf("A different action under a used request key returned %v, want already exists.", err)
	}

	// Applying for the repository installs the rule there only.
	if got := f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY,
		webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY); got.GetState() != webv1.UsageFindingState_USAGE_FINDING_STATE_APPLIED {
		t.Errorf("The applied finding is in the state %s.", got.GetState())
	}
	if limit, found := f.limit(t, alpha.repository, ReviewStepPlan); !found || limit != 2 {
		t.Errorf("The repository's plan review limit is %d (found %v), want 2.", limit, found)
	}
	if _, found := f.limit(t, beta.repository, ReviewStepPlan); found {
		t.Error("A rule of one repository holds in another repository.")
	}
	if _, found := f.limit(t, alpha.repository, ReviewStepProduct); found {
		t.Error("A rule of the plan review holds for the product review.")
	}

	// Reopening keeps the rule, and applying again changes nothing.
	f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_REOPEN, 0)
	if limit, found := f.limit(t, alpha.repository, ReviewStepPlan); !found || limit != 2 {
		t.Error("Reopening the finding removed its rule.")
	}
	f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY, webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY)
	if _, err := f.act(t, newID(t), finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, 0); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("Dismissing an applied finding returned %v, want failed precondition.", err)
	}

	// Applying for all repositories reaches the second repository. A repository's own rule wins.
	f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY, webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_ALL_REPOSITORIES)
	if limit, found := f.limit(t, beta.repository, ReviewStepPlan); !found || limit != 2 {
		t.Errorf("The second repository's limit is %d (found %v), want 2.", limit, found)
	}
	var rules int
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM usage_review_guardrails").Scan(&rules); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE usage_review_guardrails SET max_automated_review_rounds = 5 WHERE repository_id = $1`, alpha.repository)
		return err
	})
	if rules != 2 {
		t.Errorf("The applications stored %d rules, want 2.", rules)
	}
	if limit, _ := f.limit(t, alpha.repository, ReviewStepPlan); limit != 5 {
		t.Errorf("The repository's own rule lost to the rule of all repositories: %d.", limit)
	}

	// A second finding pages the open list.
	f.mustAct(t, finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_REOPEN, 0)
	product := f.seedSeries(t, beta, 4, 2, opened)
	for range 3 {
		f.closeRound(t, product)
	}
	first := f.findings(t, false, 1, "")
	if len(first.GetFindings()) != 1 || first.GetNextPageToken() == "" {
		t.Fatalf("The first page is %v, want one finding and a token.", first)
	}
	second := f.findings(t, false, 1, first.GetNextPageToken())
	if len(second.GetFindings()) != 1 || second.GetNextPageToken() != "" || second.GetFindings()[0].GetId() == first.GetFindings()[0].GetId() {
		t.Fatalf("The second page is %v, want the other finding and no token.", second)
	}
	if got := second.GetFindings()[0]; got.GetId() != finding.GetId() && got.GetGuardrail().GetWorkflowStepKey() != ReviewStepProduct {
		t.Errorf("The product review's finding names the step %q.", got.GetGuardrail().GetWorkflowStepKey())
	}
	if _, err := f.service.ListUsageFindings(t.Context(), connect.NewRequest(&webv1.ListUsageFindingsRequest{
		Handled: true, PageToken: first.GetNextPageToken(),
	})); code(err) != connect.CodeInvalidArgument {
		t.Errorf("A token of the open list on the handled list returned %v, want invalid argument.", err)
	}

	// The requests that the write refuses before it starts.
	for _, c := range []struct {
		name   string
		id     string
		action webv1.UsageFindingAction
		scope  webv1.UsageGuardrailScope
		want   connect.Code
	}{
		{"apply without a scope", finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY, 0, connect.CodeInvalidArgument},
		{"dismiss with a scope", finding.GetId(), webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY, connect.CodeInvalidArgument},
		{"no action", finding.GetId(), 0, 0, connect.CodeInvalidArgument},
		{"unknown finding", "missing", webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, 0, connect.CodeNotFound},
	} {
		if _, err := f.act(t, newID(t), c.id, c.action, c.scope); code(err) != c.want {
			t.Errorf("%s returned %v, want %s.", c.name, err, c.want)
		}
	}
}

// TestUsageFindingCountsAutomatedRounds checks that a round that the owner approved is not an
// automated round. A series whose third round waited for the owner, under the guardrail or the
// workflow's approval rule, records no finding, so an applied rule does not propose itself again.
func TestUsageFindingCountsAutomatedRounds(t *testing.T) {
	t.Parallel()
	f := newFindingsFixture(t)
	alpha := f.seedAgent(t, "claude", "Alpha")
	opened := time.Now().Add(-6 * time.Hour).UTC().Truncate(time.Second)
	plan := f.seedSeries(t, alpha, 3, 1, opened)
	f.recordTurn(t, alpha, plan.reviewer, 1, 100, opened.Add(10*time.Minute))

	approve := func(round int) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE review_rounds SET approved_by_owner = true WHERE series_id = $1 AND number = $2",
				plan.id, round)
			return err
		})
	}
	f.closeRound(t, plan)
	f.closeRound(t, plan)
	approve(3)
	f.closeRound(t, plan)
	approve(4)
	f.closeRound(t, plan)
	if open := f.findings(t, false, 0, ""); len(open.GetFindings()) != 0 {
		t.Fatalf("Two automated rounds and two rounds that the owner approved recorded %v, want no finding.", open)
	}

	// A third automated round records the finding, and it counts the automated rounds only.
	f.closeRound(t, plan)
	open := f.findings(t, false, 0, "")
	if len(open.GetFindings()) != 1 || open.GetFindings()[0].GetCompletedReviewRounds() != 3 ||
		open.GetFindings()[0].GetAmount().GetTokens() != 100 {
		t.Fatalf("Three automated rounds recorded %v, want one finding of 3 rounds with the reviewer's 100 tokens.", open)
	}
}

// TestUsageFindingEvidenceBeforeTheFirstRound checks that the evidence holds the turns of a review
// task that the lead added and a reviewer worked before the first round opened, and still leaves
// out the reviewer's turns from before the task existed.
func TestUsageFindingEvidenceBeforeTheFirstRound(t *testing.T) {
	t.Parallel()
	f := newFindingsFixture(t)
	alpha := f.seedAgent(t, "claude", "Alpha")
	opened := time.Now().Add(-6 * time.Hour).UTC().Truncate(time.Second)
	plan := f.seedSeries(t, alpha, 3, 1, opened)
	added := opened.Add(-30 * time.Minute)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE task_events SET at = $2 WHERE task_id IN (SELECT id FROM tasks WHERE series_id = $1)",
			plan.id, added)
		return err
	})
	f.recordTurn(t, alpha, plan.reviewer, 1, 5000, added.Add(-time.Minute))
	f.recordTurn(t, alpha, plan.reviewer, 2, 100, added.Add(10*time.Minute))
	f.recordTurn(t, alpha, plan.reviewer, 3, 200, opened.Add(10*time.Minute))
	for range 3 {
		f.closeRound(t, plan)
	}
	open := f.findings(t, false, 0, "")
	if len(open.GetFindings()) != 1 {
		t.Fatalf("Three completed rounds recorded %d findings, want one.", len(open.GetFindings()))
	}
	finding := open.GetFindings()[0]
	if finding.GetAmount().GetTokens() != 300 {
		t.Errorf("The finding measures %d tokens, want the 300 tokens of the review task's turns.", finding.GetAmount().GetTokens())
	}
	if !finding.GetFrom().AsTime().Equal(added) {
		t.Errorf("The finding starts at %v, want the addition of its first review task at %v.", finding.GetFrom().AsTime(), added)
	}
}

// TestFindingRefusalsAreStatements checks that the refusals of an owner's action on a finding state
// the finding's state and instruct no one.
func TestFindingRefusalsAreStatements(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]string{
		errFindingDismissd: "The finding is dismissed, so its guardrail is not applied.",
		errFindingApplied:  "The finding's guardrail is applied, so the finding is not dismissed.",
	} {
		var connectErr *connect.Error
		if !errors.As(findingWriteError(err), &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition ||
			connectErr.Message() != want {
			t.Errorf("The refusal is %v, want failed precondition with %q.", findingWriteError(err), want)
		}
	}
}
