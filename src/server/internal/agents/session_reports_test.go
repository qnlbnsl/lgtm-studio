package agents

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestSessionReportsCaptureAcceptedOutcomes(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	ctx := t.Context()
	if err := f.db.Migrate(ctx, machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.RecordSessionReport = settings.RecordAgentOutcome
	service := settings.NewService(f.db, nil, nil, ctx, settings.Options{})
	ignored := f.lead(t, f.machine(t), "working", true)
	f.turnEnd(t, ignored, ignored.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	storetest.Exec(t, f.observer, "UPDATE session_report_settings SET enabled = true")
	completed := f.lead(t, f.machine(t), "working", true)
	f.turnEnd(t, completed, completed.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.apply(t, completed.machine, func(ctx context.Context, tx *store.Tx) error {
		for range 10 {
			if err := settings.RecordAgentOutcome(ctx, tx, completed.agent, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ""); err != nil {
				return err
			}
		}
		return settings.RecordAgentOutcome(ctx, tx, completed.agent, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED, "")
	})
	lead := f.lead(t, f.machine(t), "working", true)
	const private = "private diagnostic value"
	for range 2 {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyTurnEnded(ctx, tx, lead.machine, &linkv1.TurnEnded{
				AgentId: lead.agent, StartId: lead.start, RunId: lead.run, Turn: 1,
				Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FAILED, ErrorMessage: private,
			})
		})
	}
	start := f.lead(t, f.machine(t), "starting", true)
	f.apply(t, start.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, start.machine, &linkv1.AgentStartFailed{
			AgentId: start.agent, StartId: start.start, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
		})
	})
	result, err := service.ListSessionReports(ctx, connect.NewRequest(&webv1.ListSessionReportsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	reports := result.Msg.Reports
	if len(reports) != 3 || reports[2].AgentId != completed.agent || reports[0].AgentId != start.agent || reports[1].ProjectId != lead.project || !reports[1].Automatic || reports[0].Prevention == "" {
		t.Fatal(reports)
	}
	if strings.Contains(result.Msg.String(), private) || strings.Contains(result.Msg.String(), initialRecordsGoal) {
		t.Fatal("The automatic report contained a prompt or a diagnostic.")
	}
}
