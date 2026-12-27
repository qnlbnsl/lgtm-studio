package teams_test

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The profile of an agent decides whether it files closing reports. The one of the global chat lacks
// the tool, so a call of that chat is refused.
func TestExcludedChatFilesNoReport(t *testing.T) {
	t.Parallel()
	f, _ := newArchitectureToolsFixture(t)
	if err := f.db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE chats(agent_id text, repository_id text); UPDATE session_report_settings SET enabled=true,enabled_at=CURRENT_TIMESTAMP")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.part.SubmitReport = settings.SubmitAgentReport
	req := &linkv1.CallToolRequest{AgentId: plainChatAgent, StartId: "start-2", RunId: testRun, CallId: "report",
		Tool: &linkv1.CallToolRequest_SubmitSessionReport{SubmitSessionReport: &linkv1.SubmitSessionReportRequest{Outcome: "From global chat", Improvement: "Do not save"}}}
	reply, err := f.call(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply.GetRefusal().GetSentence(), "does not have the tool submit_session_report") {
		t.Errorf("The global chat's report was answered with %v.", reply)
	}
}
