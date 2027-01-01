package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An update of the runner can end an agent while its account is used up. The agent keeps its session
// and its mark, and the sweep resumes it after the reset (issue 2955).
func TestAutomaticResumeWaitsForUsage(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		f.account, f.exhausted = recordsID(t), "codex"
		w := f.builder(t)
		report := f.started(t, w)
		f.exec(t, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE id='build'", w.ID)
		f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", w.ID)
		if !read[bool](t, f, "SELECT sign_in_id=$2 FROM agents WHERE id=$1", w.ID, f.account) {
			t.Fatal("The builder did not start on the Studio sign-in.")
		}

		f.exhausted = w.Harness
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.machine, report.ended(report.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED))
		})
		retry := func() {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.resumeMarkedAgentsWhenReady(ctx, tx, f.machine)
			})
		}
		retry()
		if !read[bool](t, f, "SELECT state='failed' AND resume_mark IS NOT NULL AND session_id='scripted-session' AND start_id=$2 FROM agents WHERE id=$1", w.ID, w.StartID) {
			t.Fatal("The agent did not wait for the reset of its account.")
		}

		f.exhausted = ""
		retry()
		if !read[bool](t, f, "SELECT state='starting' AND resume_mark IS NULL AND session_id='scripted-session' AND start_id<>$2 FROM agents WHERE id=$1", w.ID, w.StartID) {
			t.Fatal("The agent did not resume its session after the reset.")
		}
	})
}
