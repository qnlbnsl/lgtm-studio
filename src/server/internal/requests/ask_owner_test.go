package requests

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// askOwner calls the tool ask_owner of an agent in the fixture's write. A refusal commits, as a
// tool's refusal does.
func (f *fixture) askOwner(t *testing.T, agent testAgent, req *linkv1.AskOwnerRequest) (string, error) {
	t.Helper()
	var id string
	var refusal error
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		result, err := f.service.AskOwner(ctx, tx, f.machine, agent.id, req)
		var refused *agents.WorkerRefusal
		if errors.As(err, &refused) {
			refusal = err
			return nil
		}
		id = result.GetRequestId()
		return err
	})
	return id, refusal
}

func refusedWith(err error, kind linkv1.ToolRefusalKind) bool {
	var refusal *agents.WorkerRefusal
	return errors.As(err, &refusal) && refusal.Kind == kind
}

// Stage 2, part 9, sprint I: the tool ask_owner. A question carries a recommendation, its
// rationale, references, a task with its sprint, and a statement of the end result. It stays open
// past the end of the agent's turn, because the tool returns at once. "Accept" answers with the
// recommendation, and the answer reaches the agent as a message of the server, not as a command.
// A request without a recommendation or a grant refuses "Accept", as a harness's own question
// does. A lead asks for a grant that the project sets to "ask"; "Accept" records it. A worker
// names no grant, and a grant that the project does not allow is refused.
func TestAskOwner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var told []string
	f.service.SetAgentMessages(func(_ context.Context, _ *store.Tx, machineID, agentID, _, text string) error {
		told = append(told, agentID+": "+text)
		return nil
	})
	lead := f.agent(t, "", levelAsk)
	worker := f.agent(t, lead.id, levelAsk)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		// Stand-ins for the Board's tables, which this fixture does not migrate.
		if _, err := tx.Exec(ctx, `
CREATE TABLE tasks (id text PRIMARY KEY, project_id text NOT NULL, sprint_id text NOT NULL, number integer NOT NULL DEFAULT 2,
    kind integer NOT NULL DEFAULT 1, state text NOT NULL DEFAULT 'queued', subject_task_id text, series_id text, round integer,
    classification_revision bigint NOT NULL DEFAULT 1);
CREATE TABLE teams(id text,project_id text,sprint_ids text[],deleted boolean DEFAULT false);
CREATE TABLE sprints (id text PRIMARY KEY, number integer NOT NULL, project_id text,phase_id text DEFAULT 'verify');
INSERT INTO sprints VALUES ('sprint-1', 1);
CREATE TABLE end_result_statements (project_id text NOT NULL, number integer NOT NULL, removed boolean NOT NULL DEFAULT false)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
WITH team AS (INSERT INTO teams VALUES ('team-1',$1,ARRAY['sprint-1'])),
    sprint AS (UPDATE sprints SET project_id=$1),
    task AS (INSERT INTO tasks VALUES ('task-1', $1, 'sprint-1')),
    review AS (INSERT INTO tasks (id, project_id, sprint_id, kind, subject_task_id) VALUES ('review-1', $1, 'sprint-1', 3, 'task-1'))
INSERT INTO end_result_statements VALUES ($1, 2, false)`, f.project)
		return err
	})

	asked := &linkv1.AskOwnerRequest{
		Question: "Which database should the cache use?", Header: "Cache",
		Options:        []*linkv1.QuestionOption{{Label: "PostgreSQL"}, {Label: "SQLite"}},
		Recommendation: proto.String("SQLite"), Rationale: proto.String("It needs no server."),
		References: []string{"docs/cache.md"}, TaskId: proto.String("task-1"), Statement: proto.Uint32(2),
	}
	id, err := f.askOwner(t, worker, asked)
	if err != nil || id == "" {
		t.Fatalf("ask_owner was refused: %v", err)
	}
	record := f.request(t, id)
	if record.GetState() != webv1.RequestState_REQUEST_STATE_OPEN || record.GetAgentId() != worker.id ||
		record.GetQuestion().GetQuestions()[0].GetText() != asked.Question || len(record.GetQuestion().GetQuestions()[0].GetOptions()) != 2 ||
		record.GetRecommendation() != "SQLite" || record.GetRationale() != "It needs no server." ||
		!slices.Equal(record.GetReferences(), []string{"docs/cache.md"}) || record.GetTaskId() != "task-1" ||
		record.GetSprintId() != "sprint-1" || record.GetStatement() != 2 {
		t.Fatalf("The asked question shows as %v.", record)
	}
	if storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM thread_items WHERE agent_id = $1 AND request_id = $2`, worker.id, id) != 1 {
		t.Error("The question has no card in the agent's thread.")
	}
	// The tool returns at once, so the end of the agent's turn leaves the question open.
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.TurnEnded(ctx, tx, worker.id, worker.start, 1)
	})
	f.requireOpen(t, id)

	accept := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}
	before := f.commands.count()
	accepted := f.answer(t, "accept", id, accept)
	if accepted.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED || !accepted.GetAnswer().GetAccepted() ||
		accepted.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER {
		t.Errorf("The accepted question shows as %v.", accepted)
	}
	if f.commands.count() != before {
		t.Error("The answer of ask_owner queued a command; it reaches the agent as a message.")
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], worker.id+": ") || !strings.Contains(told[0], "SQLite") {
		t.Errorf("The agent was told %q, want the accepted recommendation.", told)
	}

	// Without a recommendation, "Accept" is refused, and the owner's own words answer.
	plain, err := f.askOwner(t, worker, &linkv1.AskOwnerRequest{Question: "May I rename the package?"})
	if err != nil {
		t.Fatalf("A plain question was refused: %v", err)
	}
	f.requireRefused(t, plain, accept, errNotOffered)
	words := "Yes, call it cache."
	f.answer(t, "own-words", plain, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Text: &words}}},
	}})
	if len(told) != 2 || !strings.Contains(told[1], words) {
		t.Errorf("The agent was told %q, want the owner's words.", told)
	}
	// A harness's own question cannot be accepted.
	harness := f.ask(t, lead, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "Go on?"}}}})
	f.requireRefused(t, harness, accept, errNotOffered)

	// The refusals of the tool.
	for _, tc := range []struct {
		name  string
		agent testAgent
		req   *linkv1.AskOwnerRequest
		kind  linkv1.ToolRefusalKind
	}{
		{"a blank question", worker, &linkv1.AskOwnerRequest{Question: " "}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a task of no project", worker, &linkv1.AskOwnerRequest{Question: "Q?", TaskId: proto.String("task-9")}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN},
		{"a statement that does not exist", worker, &linkv1.AskOwnerRequest{Question: "Q?", Statement: proto.Uint32(7)}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a worker's grant", worker, &linkv1.AskOwnerRequest{Question: "Q?", Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a grant that the project allows", lead, &linkv1.AskOwnerRequest{Question: "Q?", Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a same-vendor review with a task and a team", lead, &linkv1.AskOwnerRequest{Question: "Q?", TaskId: proto.String("review-1"), ReviewedSubjectId: "team-1", SameVendorReview: true}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a reviewed team without a same-vendor review", lead, &linkv1.AskOwnerRequest{Question: "Q?", ReviewedSubjectId: "team-1"}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a same-vendor review without a task", lead, &linkv1.AskOwnerRequest{Question: "Q?", SameVendorReview: true}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"a worker's same-vendor review", worker, &linkv1.AskOwnerRequest{Question: "Q?", TaskId: proto.String("review-1"), SameVendorReview: true}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
	} {
		if _, err := f.askOwner(t, tc.agent, tc.req); !refusedWith(err, tc.kind) {
			t.Errorf("ask_owner with %s returned %v, want %s.", tc.name, err, tc.kind)
		}
	}

	// A lead asks for the grant to plan, which the project asks for, and "Accept" records it. A
	// grant that the project does not allow is refused.
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET lead_may_plan = 3, lead_may_start = 2 WHERE id = $1", f.project)
		return err
	})
	if _, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "May I start workers?", Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK}); !refusedWith(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_DENIED) {
		t.Errorf("A grant that the project does not allow returned %v, want GRANT_DENIED.", err)
	}
	grant, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "May I plan two sprints?", Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN})
	if err != nil {
		t.Fatalf("The lead's request for the grant was refused: %v", err)
	}
	if got := f.request(t, grant).GetGrant(); got != webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN {
		t.Errorf("The request names the grant %v, want PLAN.", got)
	}
	f.answer(t, "grant", grant, accept)
	if !storetest.Scalar[bool](t, f.observer, "SELECT lead_may_plan_granted FROM projects WHERE id = $1", f.project) {
		t.Error("Accepting the lead's request did not record the grant.")
	}
	if len(told) != 3 || !strings.HasPrefix(told[2], lead.id+": ") {
		t.Errorf("The lead was told %q, want the grant.", told)
	}

	// Accepting a same-vendor review issues one grant and gives it to the lead. Another answer issues
	// none, and neither does an acceptance after a change of the review.
	reviews := &reviewPermissions{permission: modelpolicy.ReviewPermission{Harness: "claude", Model: "opus", Effort: "high", Account: "account-1"}}
	f.service.SetReviewPermissions(reviews)
	review := &linkv1.AskOwnerRequest{Question: "May the same vendor review it?", TaskId: proto.String("review-1"), SameVendorReview: true}
	declined, err := f.askOwner(t, lead, review)
	if err != nil {
		t.Fatal(err)
	}
	no := "No, wait for the other vendor."
	f.answer(t, "declined", declined, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Text: &no}}},
	}})
	allowed, err := f.askOwner(t, lead, review)
	if err != nil {
		t.Fatal(err)
	}
	if chosen := f.request(t, allowed).GetSameVendorReviewer(); chosen.GetHarness() != "claude" || chosen.GetModelId() != "opus" ||
		chosen.GetEffortId() != "high" || chosen.GetSignInId() != "account-1" {
		t.Fatalf("The request for a same-vendor review names the reviewer %v.", chosen)
	}
	f.answer(t, "allowed", allowed, accept)
	if want := f.project + " review-1 " + allowed; len(reviews.granted) != 1 || reviews.granted[0] != want {
		t.Errorf("The answers issued the grants %q, want %q.", reviews.granted, want)
	}
	if len(told) != 5 || strings.Contains(told[3], "grant-1") || !strings.Contains(told[4], "grant-1") || !strings.Contains(told[4], "task 1.2") {
		t.Errorf("The lead was told %q, want the grant with the acceptance alone.", told)
	}

	// An import has no review task, so the lead names the team. The review changes before the answer.
	team, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{Question: "May the same vendor review the import?", ReviewedSubjectId: "team-1",
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, SameVendorReview: true})
	if err != nil {
		t.Fatal(err)
	}
	if record := f.request(t, team); record.GetSprintId() != "sprint-1" || record.GetStatement() != 1 {
		t.Fatal(record)
	}
	reviews.changed = true
	f.answer(t, "changed", team, accept)
	if len(reviews.granted) != 1 || len(told) != 6 || strings.Contains(told[5], "user_model_grant_id") || !strings.Contains(told[5], "ask again") {
		t.Errorf("An acceptance after a change of the review gave %q and told %q.", reviews.granted, told)
	}
}

// reviewPermissions stands in for the Board, which decides on a same-vendor review.
type reviewPermissions struct {
	permission modelpolicy.ReviewPermission
	changed    bool
	granted    []string
}

func (r *reviewPermissions) AskReview(_ context.Context, _ *store.Tx, agent, project string, req *linkv1.AskOwnerRequest) (*modelpolicy.ReviewAsk, error) {
	return &modelpolicy.ReviewAsk{Lead: agent, Project: project, Task: req.GetTaskId(), Subject: req.GetReviewedSubjectId(), Permission: r.permission}, nil
}

func (r *reviewPermissions) AllowReview(_ context.Context, _ *store.Tx, ask *modelpolicy.ReviewAsk, request string) (string, bool, error) {
	if r.changed {
		return "", true, nil
	}
	r.granted = append(r.granted, ask.Project+" "+ask.Task+ask.Subject+" "+request)
	return "grant-1", false, nil
}
