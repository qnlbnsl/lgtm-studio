package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestRenewSetupAfterTurn(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), changes.Migrations(), agentfiles.Migrations()),
		"The fixture could not migrate the role texts and agent files.")
	f.service.commands = resumeCommandFixture{f.commands}
	library := &roles.Library{}
	library.UseStartSetup(agentfiles.Starts{Record: link.RecordStartFiles})
	f.service.SetRoles(library)

	lead := f.lead(t, f.connected, "starting", true)
	f.signedInChoice(t, lead)
	run := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(run))
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		// Agent files records the setup mark in the same write that calls RenewSetup.
		if _, err := tx.Exec(ctx, "INSERT INTO agent_setup_restarts (agent_id) VALUES ($1)", lead.agent); err != nil {
			return err
		}
		return f.service.RenewSetup(ctx, tx, lead.agent)
	})
	if stops := f.agentCommands(t, lead, link.CommandStopAgent); len(stops) != 0 {
		t.Fatalf("RenewSetup queued %d stops during the turn.", len(stops))
	}

	f.turnEnd(t, lead, run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	stops := f.agentCommands(t, lead, link.CommandStopAgent)
	if len(stops) != 1 || stops[0].GetStopAgent().GetStartId() != lead.start {
		t.Fatal("The end of the turn did not queue a stop of the original start.")
	}
	if starts := f.resumeStarts(t, lead.machine); len(starts) != 0 {
		t.Fatal("The renewal queued a new start before the original start ended.")
	}

	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	starts := f.resumeStarts(t, lead.machine)
	if len(starts) != 1 {
		t.Fatalf("The renewal queued %d starts, want one.", len(starts))
	}
	start := starts[0].GetStartAgent()
	if start.GetAgentId() != lead.agent || start.GetResumeSessionId() != "scripted-session" ||
		start.GetOpeningTurn() != 0 || start.GetGoal() != "" {
		t.Fatal("The renewal did not resume the original conversation without a turn.")
	}
	f.requireNote(t, lead, 3, 1, 3, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SETUP_RENEWED)
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM agent_setup_restarts WHERE agent_id = $1)", lead.agent) {
		t.Error("The renewed setup still has a restart mark.")
	}
}
