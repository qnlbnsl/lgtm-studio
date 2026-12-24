package teams_test

import (
	"context"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	architectureAgent = "0190a000-0000-7000-8000-0000000000c1"
	plainChatAgent    = "0190a000-0000-7000-8000-0000000000c2"
	projectLeadAgent  = "0190a000-0000-7000-8000-0000000000c3"
	idleArchitecture  = "0190a000-0000-7000-8000-0000000000c4"
	builderAgent      = "0190a000-0000-7000-8000-0000000000c5"
	reviewerAgent     = "0190a000-0000-7000-8000-0000000000c6"
	architectureStart = "0190a000-0000-7000-8000-0000000000d1"
)

// architectureAnswers stands in for the Architecture part and records the calls that reach it.
type architectureAnswers struct {
	calls []*linkv1.CallToolRequest
	// maps are the repositories of the map tools' calls, as the Agents part resolved them.
	maps []string
}

func (a *architectureAnswers) MapLookup(_ context.Context, _ *store.Tx, repositoryID string, req *linkv1.ArchitectureToolRequest) (*linkv1.CallToolResponse, error) {
	a.maps = append(a.maps, repositoryID)
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{
		Text: "From the saved map of " + repositoryID + "."}}}, nil
}

func (a *architectureAnswers) CallTool(_ context.Context, _ *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	if machineID != testMachine {
		return nil, connect.NewError(connect.CodeInternal, nil)
	}
	a.calls = append(a.calls, req)
	result := &linkv1.ArchitectureToolResult{Text: "The overview."}
	switch {
	case req.GetArchitecture().GetReadSource() != nil:
		result = &linkv1.ArchitectureToolResult{Source: &linkv1.ArchitectureSourceGrant{Path: req.GetArchitecture().GetReadSource().GetPath()}}
	case req.GetArchitecture().GetSubmitPlan() != nil:
		result = &linkv1.ArchitectureToolResult{Text: "The plan was accepted.", Accepted: true}
	case req.GetArchitecture().GetAnswer() != nil:
		result = &linkv1.ArchitectureToolResult{Text: "The answer is shown."}
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{Architecture: result}}, nil
}

func architectureCall(agentID, callID string, tool *linkv1.ArchitectureToolRequest) *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{AgentId: agentID, StartId: architectureStart, RunId: testRun, CallId: callID,
		Tool: &linkv1.CallToolRequest_Architecture{Architecture: tool}}
}

func architectureLookup(query string) *linkv1.ArchitectureToolRequest {
	return &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{
		Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND, Query: query,
	}}}
}

// newArchitectureToolsFixture migrates the real tables of the Agents part on SQLite in the
// process, and seeds a dedicated Architecture agent, an ordinary global chat and a project lead.
func newArchitectureToolsFixture(t *testing.T) (toolsFixture, *architectureAnswers) {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "teams.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate on SQLite: %v", err)
	}
	f := toolsFixture{db: db, part: teams.New(nil)}
	answers := &architectureAnswers{}
	f.part.SetArchitecture(answers.CallTool)
	f.part.SetMapLookup(answers.MapLookup)
	var inner error
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		// The lead needs its project, as the Agents part requires at the end of a write.
		if _, inner = tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Example', 'main', true);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ('project', 'repo', 'folder', '`+testMachine+`', '`+projectLeadAgent+`', 'Project', 'Goal', 'work', 'topic', 'main')`); inner != nil {
			return inner
		}
		_, inner = tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    active_turn, last_turn, last_item_number, thread_revision, state_thread_revision, role, chat_id, architecture_chat,
    started_by_agent_id, task)
VALUES ($1, '', $5, 'Architecture 1', 'claude', 1, 'working', false, $6, $7, 1, 1, 1, 1, 1, 'global_chat', 'chat-1', true, NULL, NULL),
       ($2, '', $5, 'Chat 2', 'claude', 1, 'working', false, 'start-2', $7, 1, 1, 1, 1, 1, 'global_chat', 'chat-2', false, NULL, NULL),
       ($3, 'project', $5, 'Lead', 'claude', 3, 'working', true, 'start-3', $7, 1, 1, 1, 1, 1, 'lead', NULL, false, NULL, NULL),
       ($4, '', $5, 'Architecture 4', 'claude', 1, 'idle', false, 'start-4', $7, NULL, 1, 1, 1, 1, 'global_chat', 'chat-4', true, NULL, NULL),
       ($8, 'project', $5, 'Builder', 'claude', 3, 'idle', false, 'start-5', $7, NULL, 1, 1, 1, 1, 'builder', NULL, false, $3, 'Build it.'),
       ($9, 'project', $5, 'Reviewer', 'claude', 1, 'idle', false, 'start-6', $7, NULL, 1, 1, 1, 1, 'reviewer', NULL, false, $3, 'Review it.')`,
			architectureAgent, plainChatAgent, projectLeadAgent, idleArchitecture, testMachine, architectureStart, testRun, builderAgent, reviewerAgent)
		if inner != nil {
			return inner
		}
		// A turn that is active opens with a message, as the Agents part requires at the end of a write.
		_, inner = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', 'Read the scan.'),
       ($2, 1, 1, transaction_timestamp(), 1, 'user', 'Hello'),
       ($3, 1, 1, transaction_timestamp(), 1, 'user', 'Build it.')`, architectureAgent, plainChatAgent, projectLeadAgent)
		return inner
	}); err != nil {
		t.Fatalf("The agents could not be seeded: %v (%#v)", err, inner)
	}
	return f, answers
}

func (f toolsFixture) receipts(t *testing.T, agentID string) int {
	t.Helper()
	var n int
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM tool_call_receipts WHERE agent_id = $1", agentID).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestArchitectureToolRoute checks the route of the Architecture tools: only the dedicated
// Architecture agent reaches them, and that agent reaches nothing else.
func TestArchitectureToolRoute(t *testing.T) {
	t.Parallel()
	f, answers := newArchitectureToolsFixture(t)

	reply, err := f.call(t, architectureCall(architectureAgent, "find-1", architectureLookup("orders")))
	if err != nil || reply.GetArchitecture().GetText() != "The overview." || len(answers.calls) != 1 {
		t.Fatalf("The Architecture agent's lookup returned %v, %v after %d calls.", reply, err, len(answers.calls))
	}
	if got := answers.calls[0]; got.GetAgentId() != architectureAgent || got.GetArchitecture().GetLookup().GetQuery() != "orders" {
		t.Fatalf("The Architecture part received %v.", got)
	}

	// No other agent reaches the Architecture tools: not a global chat without the mark, not a
	// lead or a builder beyond the map tools, not a reviewer, not an unknown agent, and not the
	// Architecture agent of another machine.
	overview := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{
		Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW}}}
	for name, call := range map[string]*linkv1.CallToolRequest{
		"an ordinary global chat":   architectureCall(plainChatAgent, "find-chat", architectureLookup("orders")),
		"a reviewer":                architectureCall(reviewerAgent, "find-reviewer", architectureLookup("orders")),
		"an unknown agent":          architectureCall("0190a000-0000-7000-8000-0000000000ff", "find-unknown", architectureLookup("orders")),
		"a project lead's overview": architectureCall(projectLeadAgent, "overview-lead", overview),
		"a builder's source read": architectureCall(builderAgent, "read-builder", &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_ReadSource{
			ReadSource: &linkv1.ArchitectureSourceRead{Path: "main.go", StartLine: 1, LineCount: 5}}}),
		"a builder's plan": architectureCall(builderAgent, "plan-builder", &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitPlan{
			SubmitPlan: &webv1.ArchitecturePlan{}}}),
	} {
		reply, err := f.call(t, call)
		if err != nil || reply.GetRefusal() == nil {
			t.Errorf("A call by %s returned %v, %v, want a refusal.", name, reply, err)
		}
	}
	if len(answers.maps) != 0 {
		t.Fatalf("A refused call reached the map: %v.", answers.maps)
	}
	// A lead and a builder of a team reach the map tools of their project's repository, which the
	// Agents part resolves from the caller, and nothing reaches the dedicated agent's tools.
	for name, agentID := range map[string]string{"a project lead": projectLeadAgent, "a builder": builderAgent} {
		reply, err := f.call(t, architectureCall(agentID, "map-"+name, architectureLookup("orders")))
		if err != nil || reply.GetArchitecture().GetText() != "From the saved map of repo." {
			t.Errorf("The map lookup of %s returned %v, %v.", name, reply, err)
		}
	}
	if len(answers.maps) != 2 || answers.maps[0] != "repo" || answers.maps[1] != "repo" {
		t.Fatalf("The map was asked for %v.", answers.maps)
	}
	var foreign *linkv1.CallToolResponse
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		foreign, err = f.part.CallTool(ctx, tx, "another-machine", architectureCall(architectureAgent, "find-foreign", architectureLookup("orders")))
		return err
	}); err != nil || foreign.GetRefusal() == nil {
		t.Errorf("A lookup from another machine returned %v, %v, want a refusal.", foreign, err)
	}
	// The Architecture agent calls only inside its turn.
	if reply, err := f.call(t, architectureCall(idleArchitecture, "find-idle", architectureLookup("orders"))); err != nil || reply.GetRefusal() == nil {
		t.Errorf("A lookup outside a turn returned %v, %v, want a refusal.", reply, err)
	}
	if len(answers.calls) != 1 {
		t.Fatalf("A refused call reached the Architecture part: %d calls.", len(answers.calls))
	}

	// The Architecture agent reaches no other tool.
	others := map[string]*linkv1.CallToolRequest{
		"start_worker":  {Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{Task: "Build it.", Harness: "claude"}}},
		"list_workers":  {Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}}},
		"list_tasks":    {Tool: &linkv1.CallToolRequest_ListTasks{ListTasks: &linkv1.ListTasksRequest{}}},
		"post":          {Tool: &linkv1.CallToolRequest_Post{Post: &linkv1.PostRequest{ToOwner: true, Text: "Hello"}}},
		"read_run":      {Tool: &linkv1.CallToolRequest_ReadActionRun{ReadActionRun: &linkv1.ReadActionRunRequest{}}},
		"read_promoted": {Tool: &linkv1.CallToolRequest_ReadPromotedChat{ReadPromotedChat: &linkv1.ReadPromotedChatRequest{}}},
		"propose":       {Tool: &linkv1.CallToolRequest_ProposePromotion{ProposePromotion: &linkv1.ProposePromotionRequest{Goal: "Build it."}}},
		"set_read_up":   {Tool: &linkv1.CallToolRequest_SetReadUp{SetReadUp: &linkv1.SetReadUpRequest{Text: "Notes"}}},
	}
	for name, req := range others {
		req.AgentId, req.StartId, req.RunId, req.CallId = architectureAgent, architectureStart, testRun, "other-"+name
		reply, err := f.call(t, req)
		if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
			t.Errorf("The Architecture agent's %s returned %v, %v, want the refusal of its assignment.", name, reply, err)
		}
	}
	if n := f.receipts(t, architectureAgent); n != 0 {
		t.Fatalf("Refusals and a lookup left %d receipts.", n)
	}
}

// TestArchitectureToolReceipts checks which Architecture tools are stored. A lookup and a source
// read are answered on each call. A plan and an answer are written once.
func TestArchitectureToolReceipts(t *testing.T) {
	t.Parallel()
	f, answers := newArchitectureToolsFixture(t)
	source := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_ReadSource{ReadSource: &linkv1.ArchitectureSourceRead{
		Path: "src/orders.go", StartLine: 1, LineCount: 40,
	}}}
	for range 2 {
		if reply, err := f.call(t, architectureCall(architectureAgent, "find", architectureLookup("orders"))); err != nil || reply.GetArchitecture() == nil {
			t.Fatalf("A lookup returned %v, %v.", reply, err)
		}
		reply, err := f.call(t, architectureCall(architectureAgent, "read", source))
		if err != nil || reply.GetArchitecture().GetSource().GetPath() != "src/orders.go" {
			t.Fatalf("A source read returned %v, %v.", reply, err)
		}
	}
	if len(answers.calls) != 4 || f.receipts(t, architectureAgent) != 0 {
		t.Fatalf("Reads reached the Architecture part %d times and left %d receipts.", len(answers.calls), f.receipts(t, architectureAgent))
	}

	plan := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_SubmitPlan{SubmitPlan: &webv1.ArchitecturePlan{}}}
	answer := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Answer{Answer: &linkv1.ArchitectureAnswerDraft{Text: "Orders are saved here."}}}
	for range 2 {
		reply, err := f.call(t, architectureCall(architectureAgent, "plan", plan))
		if err != nil || !reply.GetArchitecture().GetAccepted() {
			t.Fatalf("A plan returned %v, %v.", reply, err)
		}
		reply, err = f.call(t, architectureCall(architectureAgent, "answer", answer))
		if err != nil || reply.GetArchitecture().GetText() != "The answer is shown." {
			t.Fatalf("An answer returned %v, %v.", reply, err)
		}
	}
	if len(answers.calls) != 6 || f.receipts(t, architectureAgent) != 2 {
		t.Fatalf("Writes reached the Architecture part %d times in all and left %d receipts, want 6 and 2.", len(answers.calls), f.receipts(t, architectureAgent))
	}
	// The same call identifier with another request is refused, as for every stored tool.
	other := &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Answer{Answer: &linkv1.ArchitectureAnswerDraft{Text: "Another answer."}}}
	if _, err := f.call(t, architectureCall(architectureAgent, "answer", other)); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("A reused call identifier was answered %v.", err)
	}
	// A stored reply is not returned to an agent that lost the mark's rights: the rule runs first.
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state = 'idle', active_turn = NULL WHERE id = $1", architectureAgent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if reply, err := f.call(t, architectureCall(architectureAgent, "plan", plan)); err != nil || reply.GetRefusal() == nil || len(answers.calls) != 6 {
		t.Fatalf("A repeated plan outside a turn returned %v, %v.", reply, err)
	}
}

// TestArchitectureToolsWithoutService checks the route before the Architecture part is installed,
// and over a record of workers that knows no Architecture agent.
func TestArchitectureToolsWithoutService(t *testing.T) {
	t.Parallel()
	f, answers := newArchitectureToolsFixture(t)
	f.part.SetArchitecture(nil)
	f.part.SetMapLookup(nil)
	if _, err := f.call(t, architectureCall(architectureAgent, "find", architectureLookup("orders"))); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("A lookup without the Architecture part was answered %v.", err)
	}
	if _, err := f.call(t, architectureCall(builderAgent, "map", architectureLookup("orders"))); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("A map lookup without the Architecture part was answered %v.", err)
	}
	unknown := teams.NewWithWorkers(&fakeWorkers{})
	unknown.SetArchitecture(answers.CallTool)
	var reply *linkv1.CallToolResponse
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		reply, err = unknown.CallTool(ctx, tx, testMachine, architectureCall(architectureAgent, "find", architectureLookup("orders")))
		return err
	})
	if err != nil || reply.GetRefusal() == nil || len(answers.calls) != 0 {
		t.Fatalf("A lookup over a record without the check returned %v, %v.", reply, err)
	}
}
