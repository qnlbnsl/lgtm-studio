package roles_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Stage 1, part 5: the repository agent composes the shipped file of the role "repository". It
// lists its project and worker tools, carries its rules, and is stored for a resume.
func TestRepositoryRole(t *testing.T) {
	t.Parallel()
	library := roles.Library{}
	got, err := library.Compose(webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT, "Repository agent")
	if err != nil {
		t.Fatalf("The repository agent's instructions did not compose: %v", err)
	}
	lead, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, "Repository agent")
	if got.Role != webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT || got.Text == lead.Text ||
		!strings.HasPrefix(got.Text, "LGTM Studio calls you Repository agent.\n\n# Repository agent\n") {
		t.Fatal("The repository agent must compose its own file, not the lead's.")
	}
	for _, tool := range []string{
		"start_project", "list_projects", "read_project", "stop_project", "merge_project",
		"archive_project", "restore_project", "delete_project", "post", "set_read_up", "list_plan", "set_plan_goal", "remove_plan_goal",
		"start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
	} {
		if !strings.Contains(got.Text, "| `"+tool+"` |") {
			t.Errorf("The repository agent's instructions do not list the tool %s in their table.", tool)
		}
	}
	for _, rule := range []string{
		"Start a project only for work that the owner asked for.",
		"Keep the main checkout on the base branch",
		"Never change a project's worktree",
		"Change the base branch only through `merge_project`.",
		"Never install, update, restart or stop them",
	} {
		if !strings.Contains(got.Text, rule) {
			t.Errorf("The repository agent's instructions lack the rule %q.", rule)
		}
	}

	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "roles_repository"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE agents (id text PRIMARY KEY); INSERT INTO agents VALUES ('agent-1')")
		return err
	}); err != nil {
		t.Fatalf("The agents table could not be made: %v", err)
	}
	if err := db.Migrate(t.Context(), roles.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := got.Save(ctx, tx, "machine-1", "agent-1", "start-1"); err != nil {
			return err
		}
		role, found, err := roles.RoleOf(ctx, tx, "agent-1")
		if err == nil && (!found || role != webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT) {
			t.Errorf("The stored role is %v, want the repository agent's, which a resume composes again.", role)
		}
		return err
	}); err != nil {
		t.Fatalf("The repository agent's instructions could not be stored: %v", err)
	}
}

func TestRepositoryChatInstructions(t *testing.T) {
	l := roles.Library{}
	for _, chat := range []string{"", "chat"} {
		start := &linkv1.StartAgent{ChatId: chat, ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}
		got, _, err := l.ComposeStart(t.Context(), nil, webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT, "Repository agent", "project", "claude", start, "")
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(got.Text))
		if !bytes.Equal(start.InstructionsSha256, sum[:]) {
			t.Fatal("Role hash does not match instructions")
		}
		for _, tool := range []string{"list_projects", "include_archived", "restore_project", "delete_project", "to_project_id"} {
			if !strings.Contains(got.Text, "`"+tool+"`") {
				t.Errorf("Missing %s", tool)
			}
		}
		for _, tool := range []string{"start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker", "to_agent_ids", "to_team"} {
			if strings.Contains(got.Text, "`"+tool+"`") != (chat == "") {
				t.Errorf("Wrong worker instruction for chat %q: %s", chat, tool)
			}
		}
	}
}

func TestRepositoryStartsWithoutApprovalWalkthrough(t *testing.T) {
	t.Parallel()
	got, err := (&roles.Library{}).Compose(webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT, "Repository agent")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Text, "valid `AGENTS.md`") {
		t.Fatal("Missing automatic repository instructions.")
	}
	for _, stale := range []string{"Let agents use", "Approve", "Refuse", "Open file", "awaiting approval", "walkthrough"} {
		if strings.Contains(got.Text, stale) {
			t.Errorf("The repository role still prompts for %q.", stale)
		}
	}
}
