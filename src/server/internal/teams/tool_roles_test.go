package teams_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
)

// The server refuses a tool to every role that does not have it, whatever tools the agent's own
// machine offers. A new tool of the contract fails this test until it is placed in a group.
func TestServerRefusesToolsByRole(t *testing.T) {
	t.Parallel()
	leads := []string{"lead", "team_lead"}
	workers := []string{"builder", "test_writer", "reviewer"}
	groups := []struct {
		name    string
		allowed []string
		refusal linkv1.ToolRefusalKind
		tools   []protoreflect.Name
	}{
		{"workers and sprints", leads, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD, []protoreflect.Name{
			"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers", "answer_worker", "repair_checkout",
			"plan_sprint", "update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task", "write_end_result",
			"move_project", "start_review_round", "close_review_round", "read_promoted_chat", "read_import_extras", "finish_import"}},
		{"own task", workers, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_WORKER, []protoreflect.Name{"claim_task", "finish_task"}},
		{"repository", nil, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT, []protoreflect.Name{
			"start_project", "list_projects", "read_project", "message_project", "stop_project", "merge_project", "archive_project",
			"restore_project", "delete_project", "list_plan", "set_plan_goal", "remove_plan_goal"}},
	}
	// These tools are open to more than one kind of agent, or their own part checks the caller.
	// The tests of those parts cover them.
	elsewhere := []protoreflect.Name{"list_tasks", "read_task", "post", "read_posts", "record_mocks", "record_design",
		"request_personal_file", "run_tests", "read_test_run", "ask_owner", "reply_on_mockup", "run_action", "read_action_run",
		"openpencil", "propose_promotion", "set_read_up", "browser_tab", "submit_session_report", "read_design_record",
		"start_import_preview", "defer_import_baseline", "record_ui_inventory", "capture_ui_page", "check_ui_item",
		"decide_ui_region", "add_ui_flow", "save_handoff", "architecture"}

	f := newBoardToolsFixture(t, &fakeWorkers{})
	// The real check of a lead, and not the stand-in of the fixture.
	realCheck := teams.New(nil)
	f.part.SetRepositories(&fakeRepositories{})
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN kind text NOT NULL DEFAULT 'work', ADD COLUMN archived boolean NOT NULL DEFAULT false,
    ADD COLUMN import_status smallint NOT NULL DEFAULT 1;
ALTER TABLE agents ADD COLUMN session_id text, ADD COLUMN chat_id text, ADD COLUMN chat_retired boolean NOT NULL DEFAULT false,
    ADD COLUMN permission_level integer NOT NULL DEFAULT 2, ADD COLUMN requested_level integer, ADD COLUMN architecture_chat boolean NOT NULL DEFAULT false`); err != nil {
			return err
		}
		for _, role := range slices.Concat(leads[1:], workers) {
			if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, state)
VALUES ($1, 'p1', $2, $1, $1, $3, 'claude', 'working')`, role, testMachine, testLead); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	placed := map[protoreflect.Name]bool{}
	for _, name := range elsewhere {
		placed[name] = true
	}
	tools := (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor().Oneofs().ByName("tool").Fields()
	calls := 0
	for _, group := range groups {
		for _, name := range group.tools {
			placed[name] = true
			field := tools.ByName(name)
			if field == nil {
				t.Errorf("The contract has no tool %s.", name)
				continue
			}
			for _, role := range slices.Concat(leads, workers) {
				if slices.Contains(group.allowed, role) {
					continue
				}
				agent := role
				if role == "lead" {
					agent = testLead
				}
				calls++
				req := &linkv1.CallToolRequest{AgentId: agent, StartId: testStart, RunId: testRun, CallId: fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x300+calls)}
				message := req.ProtoReflect()
				message.Set(field, message.NewField(field))
				part := f
				if group.name == "workers and sprints" && !slices.Contains(boardTools, name) {
					part.part = realCheck
				}
				reply, err := part.call(t, req)
				if err != nil || reply.GetRefusal().GetKind() != group.refusal {
					t.Errorf("%s by a %s returned %v, %v, want the refusal %v.", name, role, reply, err, group.refusal)
				}
			}
		}
	}
	for i := range tools.Len() {
		if name := tools.Get(i).Name(); !placed[name] {
			t.Errorf("The tool %s is in no group. Say which roles have it.", name)
		}
	}
}

// boardTools are the lead's tools that need the Board part.
var boardTools = []protoreflect.Name{"plan_sprint", "update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task",
	"write_end_result", "move_project", "start_review_round", "close_review_round"}
