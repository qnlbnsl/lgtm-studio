package teams_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

type chatWrites struct {
	chat, goal, repository, text string
	calls                        int
	err                          error
}

func (w *chatWrites) ProposeAgentPromotion(_ context.Context, _ *store.Tx, chatID, goal string) (string, error) {
	w.calls++
	w.chat, w.goal = chatID, goal
	return "proposal", w.err
}

func (w *chatWrites) SetAgentReadUp(_ context.Context, _ *store.Tx, repositoryID, text string) error {
	w.calls++
	w.repository, w.text = repositoryID, text
	return w.err
}

func TestRepositoryChatTools(t *testing.T) {
	t.Parallel()
	checkRepositoryChatTools(t, newToolsFixture(t, "teams_chat_tools", &fakeWorkers{}))
}

func TestRepositoryChatToolsSQLite(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations()); err != nil {
		t.Fatal(err)
	}
	workflowtest.RoleTexts(t, db)
	checkRepositoryChatTools(t, toolsFixture{db: db, part: teams.NewWithWorkers(&fakeWorkers{})})
}

func checkRepositoryChatTools(t *testing.T, f toolsFixture) {
	writes := &chatWrites{}
	f.part.SetRepositoryChats(writes)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE repositories (id text PRIMARY KEY, removed boolean);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, role text, project_id text);
CREATE TABLE projects (id text PRIMARY KEY, repository_id text, lead_agent_id text, kind text, archived boolean, deleted boolean);
CREATE TABLE chats (id text PRIMARY KEY, agent_id text UNIQUE, scope text, repository_id text, promoted_project_id text);
INSERT INTO repositories VALUES ('books', false), ('gone', true);
INSERT INTO agents (id, machine_id, state) VALUES
    ('own', 'machine-1', 'working'), ('canonical', 'machine-1', 'working'),
    ('global', 'machine-1', 'working'), ('lead', 'machine-1', 'working'),
    ('promoted', 'machine-1', 'working'), ('removed', 'machine-1', 'working'),
    ('away', 'machine-2', 'working'), ('idle', 'machine-1', 'idle');
INSERT INTO projects VALUES
    ('main', 'books', 'canonical', 'repository', false, false),
    ('other', 'books', 'work', 'work', false, false),
    ('old', 'books', 'archived', 'repository', true, false),
    ('deleted', 'books', 'deleted', 'repository', false, true),
    ('gone', 'gone', 'gone-agent', 'repository', false, false),
    ('elsewhere', 'books', 'elsewhere', 'repository', false, false);
ALTER TABLE projects ADD COLUMN import_start_commit text;
ALTER TABLE projects ADD COLUMN import_request_id text;
ALTER TABLE projects ADD COLUMN machine_id text;
CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
CREATE TABLE import_discovery(project_id text, part text, single_product boolean DEFAULT false, state text DEFAULT 'reported', waived boolean DEFAULT false);
CREATE TABLE import_choices(project_id text, kind text, request_id text);
CREATE TABLE requests(id text, project_id text, open boolean, outcome integer);
INSERT INTO import_discovery(project_id,part) VALUES('other','products');
INSERT INTO project_stages VALUES ('other','define');
UPDATE agents SET role = 'lead', project_id = 'main' WHERE id = 'canonical';
UPDATE agents SET role = 'repository_chat' WHERE id IN ('own', 'promoted', 'removed', 'away', 'idle');
UPDATE agents SET role = 'project_chat' WHERE id = 'lead';
UPDATE agents SET role = 'global_chat' WHERE id = 'global';
INSERT INTO agents VALUES
    ('work', 'machine-1', 'working', 'lead', 'other'),
    ('other-lead', 'machine-1', 'working', 'lead', 'main'),
    ('archived', 'machine-1', 'working', 'lead', 'old'),
    ('deleted', 'machine-1', 'working', 'lead', 'deleted'),
    ('gone-agent', 'machine-1', 'working', 'lead', 'gone'),
    ('elsewhere', 'machine-2', 'working', 'lead', 'elsewhere');
INSERT INTO chats VALUES
    ('conversation', 'own', 'repository', 'books', NULL),
    ('overall', 'global', 'global', NULL, NULL),
    ('side', 'lead', 'project', 'books', NULL),
    ('old', 'promoted', 'repository', 'books', 'project'),
    ('removed', 'removed', 'repository', 'gone', NULL),
    ('remote', 'away', 'repository', 'books', NULL),
    ('other', 'idle', 'repository', 'books', NULL)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	propose := func(agent, id, goal string) *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{AgentId: agent, StartId: testStart, RunId: testRun, CallId: id,
			Tool: &linkv1.CallToolRequest_ProposePromotion{ProposePromotion: &linkv1.ProposePromotionRequest{Goal: goal}}}
	}
	save := func(agent, id, text string) *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{AgentId: agent, StartId: testStart, RunId: testRun, CallId: id,
			Tool: &linkv1.CallToolRequest_SetReadUp{SetReadUp: &linkv1.SetReadUpRequest{Text: text}}}
	}
	refused := func(req *linkv1.CallToolRequest, want linkv1.ToolRefusalKind) {
		t.Helper()
		reply, err := f.call(t, req)
		kind := reply.GetRefusal().GetKind()
		// An agent outside the repository's own project fails already at its assignment.
		if kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
			kind = want
		}
		if err != nil || kind != want || reply.GetRefusal().GetSentence() == "" {
			t.Fatalf("%s of %s returned %v, %v, want %v.", req.CallId, req.AgentId, reply, err, want)
		}
	}
	for _, agent := range []string{"work", "other-lead", "archived", "deleted", "gone-agent", "elsewhere", "global", "lead", "promoted", "removed", "away", "idle"} {
		want := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT
		if agent == "idle" {
			want = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING
		}
		refused(propose(agent, "propose", "Index books"), want)
		refused(save(agent, "save", "The index is local."), want)
	}
	refused(propose("canonical", "propose", "Index books"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT)
	invalid := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST
	refused(save("canonical", "blank", " "), invalid)
	refused(propose("own", "blank", " "), invalid)
	refused(propose("own", "long", strings.Repeat("a", 32_769)), invalid)
	refused(save("own", "zero", "a\x00b"), invalid)
	refused(save("own", "oversize", strings.Repeat("é", 8_193)), invalid)
	if writes.calls != 0 {
		t.Fatal("A caller or argument that failed validation reached the chat service.")
	}

	// A lost reply must never create a second proposal or overwrite a later edit.
	for range 2 {
		reply, err := f.call(t, propose("own", "propose", "Index books"))
		if err != nil || reply.GetProposePromotion().GetPromotionId() != "proposal" {
			t.Fatalf("propose_promotion returned %v, %v.", reply, err)
		}
		reply, err = f.call(t, save("own", "save", "The index is local."))
		if err != nil || reply.GetSetReadUp() == nil {
			t.Fatalf("set_read_up returned %v, %v.", reply, err)
		}
	}
	if writes.calls != 2 || writes.chat != "conversation" || writes.goal != "Index books" ||
		writes.repository != "books" || writes.text != "The index is local." {
		t.Fatalf("Unexpected chat writes %+v.", writes)
	}
	for range 2 {
		reply, err := f.call(t, save("canonical", "import", "The main checkout is ready."))
		if err != nil || reply.GetSetReadUp() == nil {
			t.Fatalf("The repository agent could not save its import summary: %v, %v", reply, err)
		}
	}
	if writes.calls != 3 || writes.repository != "books" || writes.text != "The main checkout is ready." {
		t.Fatal("The repository agent did not save the summary exactly once in its own repository.")
	}
	writes.err = connect.NewError(connect.CodeFailedPrecondition, errors.New("A proposal is already waiting."))
	refused(propose("own", "pending", "Another goal"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)
	writes.err = nil
	// The same work lead can publish only for an active direct import.
	setScope := func(sql string) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	setScope("UPDATE projects SET machine_id='machine-1',kind='import',import_request_id='request' WHERE id='other'")
	setScope("DELETE FROM workflow_runs WHERE project_id='other'")
	refused(save("work", "missing-head", "Missing starting commit"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT)
	setScope("UPDATE projects SET import_start_commit='head' WHERE id='other'")
	if reply, err := f.call(t, save("work", "direct", "Verified entry points.")); err != nil || reply.GetSetReadUp() == nil || writes.repository != "books" || writes.text != "Verified entry points." {
		t.Fatalf("Direct lead: %v %v %+v", reply, err, writes)
	}
	single := func(agent, id string) *linkv1.CallToolRequest {
		req := save(agent, id, "One product across the website and server.")
		req.GetSetReadUp().SingleProduct = true
		return req
	}
	refused(single("canonical", "single"), invalid)
	refused(single("own", "single"), invalid)
	setScope("INSERT INTO import_choices VALUES('other','products','q')")
	refused(single("work", "missing"), invalid)
	setScope("INSERT INTO requests VALUES('q','other',true,0)")
	refused(single("work", "open"), invalid)
	setScope(fmt.Sprintf("UPDATE requests SET open=false,outcome=%d", webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	refused(single("work", "answered"), invalid)
	setScope(fmt.Sprintf("UPDATE requests SET outcome=%d", webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN))
	// A single product is the owner's Products step, so it follows every report.
	setScope("UPDATE import_discovery SET state='failed'")
	refused(single("work", "unsettled"), invalid)
	setScope("UPDATE import_discovery SET waived=true")
	if reply, err := f.call(t, single("work", "single")); err != nil || reply.GetSetReadUp() == nil {
		t.Fatalf("Single product: %v %v", reply, err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var settled bool
		err := tx.QueryRow(ctx, "SELECT single_product AND NOT EXISTS (SELECT 1 FROM import_choices WHERE kind='products') AND (SELECT count(*) FROM requests)=1 FROM import_discovery WHERE project_id='other' AND part='products'").Scan(&settled)
		if err == nil && !settled {
			return errors.New("single product was not recorded independently of questions")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	setScope("UPDATE project_stages SET phase_id='import' WHERE project_id='other'")
	refused(single("work", "late"), invalid)
	setScope("UPDATE project_stages SET phase_id='done' WHERE project_id='other'")
	refused(save("work", "done", "Already delivered"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT)

	writes.err = connect.NewError(connect.CodeInvalidArgument, errors.New("Invalid summary."))
	refused(save("own", "bad", "Invalid"), invalid)
	writes.err = connect.NewError(connect.CodeNotFound, errors.New("The repository is unavailable."))
	refused(save("own", "missing", "Unavailable"), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)

	writes.err = connect.NewError(connect.CodeUnavailable, errors.New("Try again."))
	retry := save("own", "retry", "Try again.")
	if _, err := f.call(t, retry); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("Expected a retryable call, got %v.", err)
	}
	writes.err = nil
	if reply, err := f.call(t, retry); err != nil || reply.GetSetReadUp() == nil {
		t.Fatalf("A retry after an unavailable service returned %v, %v.", reply, err)
	}
}
