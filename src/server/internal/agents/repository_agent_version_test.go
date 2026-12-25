package agents

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// The repository agent keeps the prompt of its conversation in every resume. When its saved session is
// gone, the new conversation has the newest version of the profile.
func TestRepositoryAgentsNewConversationHasTheNewestPrompt(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", lead.project)
	setupImportInstructions(t, f.actionsFixture)
	workflowtest.Exec(t, f.db, actionTables)
	workflowtest.OtherWork(t, f.db)
	f.service.Workflows = workflow.NewService(f.db)
	workflowtest.Adopt(t, f.db)
	profile := func(version int, prompt string) {
		t.Helper()
		body, err := protojson.Marshal(&webv1.AgentProfile{Id: "repository-agent", Name: "Repository agent", Purpose: "Looks after it", Prompt: prompt,
			Permissions: []string{"repository.read", "repository.write"}})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		workflowtest.Exec(t, f.db, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'repository-agent', $1, 'Repository agent', $2, $3, 'approved', now())`, version, body, sum[:])
	}
	// again ends the running start for a reason, resumes the agent, and returns the prompt of the next start.
	again := func(reason linkv1.AgentReportReason) string {
		t.Helper()
		if reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			f.intent(t, lead, false, true)
		}
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, reason))
		})
		if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
			storetest.Exec(t, f.observer, "UPDATE agents SET failure_reason='session_missing' WHERE id=$1", lead.agent)
		}
		var refused error
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, refused = f.service.resumeAgent(ctx, tx, lead.agent, "Go on.")
			return nil
		})
		if refused != nil {
			t.Fatal(refused)
		}
		lead.start, lead.run = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", lead.agent), recordsID(t)
		if fresh := f.lastStart(t).ResumeSessionId == nil; fresh != (reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED) {
			t.Fatalf("The start after %s opens a new session: %t.", reason, fresh)
		}
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(lead.run))
		})
		return storetest.Scalar[string](t, f.observer, "SELECT text FROM role_instructions WHERE agent_id=$1 AND start_id=$2", lead.agent, lead.start)
	}
	profile(1, "The first version.")
	if text := again(linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED); strings.Contains(text, "The first version.") {
		t.Fatal("The change reached a resumed conversation.")
	}
	if text := again(linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED); !strings.Contains(text, "The first version.") {
		t.Fatalf("The new conversation has the prompt %q.", text)
	}
	profile(2, "The second version.")
	if text := again(linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED); !strings.Contains(text, "The first version.") {
		t.Fatalf("The resumed conversation has the prompt %q.", text)
	}
	if text := again(linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED); !strings.Contains(text, "The second version.") {
		t.Fatalf("The next conversation has the prompt %q.", text)
	}
	if got := storetest.Rows[int](t, f.observer, "SELECT profile_version FROM workflow_run_receipts WHERE profile_id='repository-agent' ORDER BY 1"); len(got) != 3 {
		t.Fatalf("The versions %v were received, want 0, 1 and 2.", got)
	}
}
