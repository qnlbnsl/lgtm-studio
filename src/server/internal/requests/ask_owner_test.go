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
CREATE TABLE tasks (id text PRIMARY KEY, project_id text NOT NULL, sprint_id text NOT NULL);
CREATE TABLE end_result_statements (project_id text NOT NULL, number integer NOT NULL, removed boolean NOT NULL DEFAULT false)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
WITH task AS (INSERT INTO tasks VALUES ('task-1', $1, 'sprint-1'))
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
}
