package teams_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestReadPromotedChat(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "teams_promoted_chat", projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations())
	f := toolsFixture{db: db, part: teams.New(nil)}
	exec := func(sql string) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
INSERT INTO repositories(id, name, main_branch, remote_omitted) VALUES ('repo', 'Example', 'main', true);
INSERT INTO projects(id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target)
VALUES ('project', 'repo', 'folder', 'machine-1', 'lead', 'Project', 'Goal', 'work', 'topic', 'main');
INSERT INTO agents(id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    active_turn, last_turn, last_item_number, thread_revision, state_thread_revision, promotion_source_agent_id, promotion_source_last_item)
VALUES ('lead', 'project', 'machine-1', 'Lead', 'codex', 1, 'working', true, 'start', 'run', 26, 26, 26, 26, 26, 'chat', 25);
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text)
SELECT 'lead', n, 1, now(), n, CASE WHEN n = 1 THEN 'user' ELSE 'agent' END,
    CASE WHEN n = 4 THEN repeat('x', 32768) ELSE 'Message ' || n END FROM generate_series(1, 20) AS n;
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text, origin, delivery, post_id)
VALUES ('lead', 21, 1, now(), 21, 'user', 'System', 'lgtm_studio', 'steered', NULL),
       ('lead', 22, 1, now(), 22, 'user', 'Withheld', 'owner', 'not_delivered', NULL),
       ('lead', 23, 1, now(), 23, 'user', 'Post', 'owner', 'steered', 'post'),
       ('lead', 26, 26, now(), 26, 'user', 'New project goal', 'owner', 'began_turn', NULL);
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, note_kind, note_subject)
VALUES ('lead', 24, 1, now(), 24, 'note', 1, 'Internal');
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, tool_title, tool_status, tool_revision)
VALUES ('lead', 25, 1, now(), 25, 'tools', 'Private tool input', 1, 1);
INSERT INTO agents(id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    active_turn, last_turn, last_item_number, thread_revision, state_thread_revision, role, started_by_agent_id, task)
VALUES ('team', 'project', 'machine-1', 'Team lead', 'codex', 1, 'working', true, 'team-start', 'run',
    1, 1, 1, 1, 1, 'team_lead', 'lead', 'Review');
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text)
VALUES ('team', 1, 1, now(), 1, 'user', 'Review');`)

	req := &linkv1.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "read",
		Tool: &linkv1.CallToolRequest_ReadPromotedChat{ReadPromotedChat: &linkv1.ReadPromotedChatRequest{}}}
	call := func(before *string) *linkv1.CallToolResponse {
		t.Helper()
		req.GetReadPromotedChat().Before = before
		reply, err := f.call(t, req)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	last := call(nil).GetReadPromotedChat()
	if len(last.GetMessages()) != 16 || last.Messages[0].Number != "5" || last.Messages[15].Text != "Message 20" ||
		last.Messages[15].Author != linkv1.PromotedChatAuthor_PROMOTED_CHAT_AUTHOR_AGENT || last.GetNextBefore() != "5" {
		t.Fatalf("The newest page included messages outside the chat or lost the cursor: %v", last)
	}
	middle := call(last.NextBefore).GetReadPromotedChat()
	if len(middle.GetMessages()) != 1 || middle.Messages[0].Text != strings.Repeat("x", 32768) || middle.GetNextBefore() != "4" {
		t.Fatal("The byte limit split or skipped a complete message.")
	}
	first := call(middle.NextBefore).GetReadPromotedChat()
	if len(first.GetMessages()) != 3 || first.NextBefore != nil || first.Messages[0].Text != "Message 1" ||
		first.Messages[0].Author != linkv1.PromotedChatAuthor_PROMOTED_CHAT_AUTHOR_OWNER {
		t.Fatalf("The first page omitted the original owner message or advertised earlier messages: %v", first)
	}
	if !proto.Equal(call(proto.String("999")).GetReadPromotedChat(), last) {
		t.Fatal("An oversized cursor read past the imported conversation.")
	}
	for _, invalid := range []string{"", "0", "+1", "-2", "12345678901234567890"} {
		if call(proto.String(invalid)).GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
			t.Fatalf("The server accepted the invalid cursor %q.", invalid)
		}
	}

	// Use the same call identifier to prove that no cached result bypasses a fresh check.
	req.AgentId, req.StartId = "team", "team-start"
	if call(nil).GetRefusal() == nil {
		t.Fatal("The team lead could read the project lead's conversation.")
	}
	req.AgentId, req.StartId = "lead", "start"
	req.RunId = "stale"
	if call(nil).GetRefusal() == nil {
		t.Fatal("An old run read the conversation.")
	}
	req.RunId = "run"
	exec("UPDATE projects SET archived = true")
	if call(nil).GetRefusal() == nil {
		t.Fatal("A lead read the history after archival.")
	}
	exec("UPDATE projects SET archived = false; UPDATE agents SET promotion_source_agent_id = NULL, promotion_source_last_item = NULL")
	if call(nil).GetRefusal() == nil {
		t.Fatal("A lead without a promoted chat read its project thread.")
	}
}
