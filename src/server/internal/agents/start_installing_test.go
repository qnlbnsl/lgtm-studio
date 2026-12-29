package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A start does not time out while its machine installs development tools for it. Its time counts from the
// last report, and an installation without an end is named when the server gives up.
func TestStartThatInstallsAToolDoesNotTimeOut(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		agent := f.agents(1, f.machine, "starting")[0]
		var start string
		read := func() *webv1.Agent {
			f.t.Helper()
			var record *webv1.Agent
			if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
				if err = tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id=$1", agent).Scan(&start); err != nil {
					return err
				}
				record, err = scanAgentCollectionRecord(tx.QueryRow(ctx, agentCollectionSelect+" WHERE a.id=$1", agent))
				return err
			}); err != nil {
				f.t.Fatal(err)
			}
			return record
		}
		report := func(startID, tool string) {
			f.t.Helper()
			f.apply(func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartInstalling(ctx, tx, f.machine, &linkv1.AgentStartInstalling{
					AgentId: agent, StartId: startID, RunId: recordsID(f.t), Tool: tool,
				})
			})
		}
		sweepAfter := func(after time.Duration, want webv1.AgentState) *webv1.Agent {
			f.t.Helper()
			if err := f.service.Sweep(f.t.Context(), time.Now().Add(after)); err != nil {
				f.t.Fatal(err)
			}
			record := read()
			if record.State != want {
				f.t.Fatalf("After %v the agent is %v, want %v.", after, record.State, want)
			}
			return record
		}
		read()
		// The start is older than its own limit when the report about the second tool arrives.
		f.exec("UPDATE agents SET created_at=$2 WHERE id=$1", agent, time.Now().Add(-time.Hour))
		report(start, "node")
		if tool := read().GetInstallingTool(); tool != "node" {
			f.t.Errorf("The agent installs %q, want node.", tool)
		}
		report(recordsID(f.t), "another start")
		if tool := read().GetInstallingTool(); tool != "node" {
			f.t.Errorf("A report of another start changed the tool to %q.", tool)
		}
		sweepAfter(17*time.Minute, webv1.AgentState_AGENT_STATE_STARTING)

		// The rest of the start has the usual limit again.
		report(start, "")
		if record := read(); record.InstallingTool != nil {
			f.t.Errorf("The agent still installs %q.", record.GetInstallingTool())
		}
		sweepAfter(7*time.Minute, webv1.AgentState_AGENT_STATE_STARTING)

		report(start, "go")
		failed := sweepAfter(19*time.Minute, webv1.AgentState_AGENT_STATE_FAILED)
		if failed.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT || failed.InstallingTool != nil {
			f.t.Errorf("The start failed with %v and installs %q.", failed.Failure, failed.GetInstallingTool())
		}
		f.requireCount(1, "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND note_subject='The installation of the development tool go did not finish in time.'", agent)

		// A late report changes nothing in an agent that ended.
		report(start, "node")
		f.requireCount(1, "SELECT count(*) FROM agents WHERE id=$1 AND start_installing_tool='go'", agent)
	})
}

// A repeated report of the same installation, or of its end, does not extend the time of the start.
func TestRepeatedInstallationReportRenewsNothing(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"go", ""} {
		t.Run("tool "+tool, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(f *sweepFixture) {
				agent := f.agents(1, f.machine, "starting")[0]
				report := func(tool string) {
					f.t.Helper()
					f.apply(func(ctx context.Context, tx *store.Tx) error {
						var start string
						if err := tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id=$1", agent).Scan(&start); err != nil {
							return err
						}
						return f.service.ApplyAgentStartInstalling(ctx, tx, f.machine, &linkv1.AgentStartInstalling{
							AgentId: agent, StartId: start, RunId: recordsID(f.t), Tool: tool,
						})
					})
				}
				report("go")
				if tool != "go" {
					report(tool)
				}
				// The first report is older than every limit.
				f.exec("UPDATE agents SET created_at=$2, start_installing_at=$2 WHERE id=$1", agent, time.Now().Add(-time.Hour))
				report(tool)
				f.sweep()
				f.requireCount(1, "SELECT count(*) FROM agents WHERE id=$1 AND state='failed' AND failure_reason='start_timed_out'", agent)
			})
		})
	}
}

// Without an installation, or after it, the usual limit of a start holds.
func TestStartTimesOutAfterItsInstallation(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(f *sweepFixture) {
		f.agents(1, f.machine, "starting")
		f.exec("UPDATE agents SET created_at=$1, start_installing_at=$2", time.Now().Add(-time.Hour), time.Now().Add(-9*time.Minute))
		f.sweep()
		f.requireCount(1, "SELECT count(*) FROM agents WHERE state='failed' AND failure_reason='start_timed_out'")
		f.requireCount(0, "SELECT count(*) FROM thread_items WHERE note_subject LIKE '%installation%'")
	})
}
