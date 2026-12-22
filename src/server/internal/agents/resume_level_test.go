package agents

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// describedLevels is a signed-in description of a harness that offers the levels.
func describedLevels(t *testing.T, levels ...webv1.PermissionLevel) []byte {
	t.Helper()
	choice, err := proto.Marshal(&webv1.HarnessChoice{Result: &webv1.HarnessChoice_Description{
		Description: &webv1.HarnessDescription{SignedIn: true, Levels: levels},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return choice
}

// TestResumeChecksTheLevelThatTheHarnessOffers holds review M6 of issue 272: the owner's Resume of
// an agent at a level that its harness's description leaves out is refused with the fixed
// sentence before any start is created, and the same agent resumes once the level is offered.
func TestResumeChecksTheLevelThatTheHarnessOffers(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	f.service.commands = resumeCommandFixture{f.commands}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	lead := f.lead(t, f.connected, "stopped", false)
	f.signedInChoice(t, lead)
	describe := func(levels ...webv1.PermissionLevel) {
		t.Helper()
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE harness_choices SET result = $2 WHERE machine_id = $1", lead.machine, describedLevels(t, levels...))
			return err
		})
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyIsolation(ctx, tx, lead.machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}, time.Now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", lead.machine); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET permission_level = $2 WHERE id = $1", lead.agent, int32(levelAsk))
		return err
	})
	resume := func() error {
		_, err := callAction(t, f, client.ResumeAgent, &webv1.ResumeAgentRequest{AgentId: lead.agent}, actionKey(t))
		return err
	}

	describe(levelReadOnly, levelEdit, levelAutomatic, levelFull)
	requireActionRefusal(t, resume(), connect.CodeFailedPrecondition, "This harness does not offer that permission level.")
	if starts := f.resumeStarts(t, lead.machine); len(starts) != 0 {
		t.Fatalf("A Resume refused for its level queued %d starts.", len(starts))
	}
	describe(levelReadOnly, levelAsk, levelEdit, levelAutomatic, levelFull)
	if err := resume(); err != nil {
		t.Fatalf("The agent did not resume at a level that its harness offers: %v", err)
	}
}

// TestAutomaticResumeRefusedForItsLevel holds review M6 of issue 272: after a restart of the
// machine, the automatic resume of a lead at a level that its harness's description leaves out
// creates no start, and the lead stays failed with the reason that names the refusal.
func TestAutomaticResumeRefusedForItsLevel(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	_, newRun := f.restartClient(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, lead.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	startsBefore := len(f.resumeStarts(t, f.connected))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET permission_level = $2 WHERE id = $1", lead.agent, int32(levelAsk)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE harness_choices SET result = $2 WHERE machine_id = $1", f.connected,
			describedLevels(t, levelReadOnly, levelEdit, levelAutomatic, levelFull))
		return err
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	if len(f.resumeStarts(t, f.connected)) != startsBefore {
		t.Fatal("An automatic resume at a level that the harness does not offer queued a start.")
	}
	record := f.record(t, lead.agent)
	if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED || f.resumeMark(t, lead) != "" ||
		record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_LEVEL_NOT_OFFERED {
		t.Fatalf("The lead is %v with the failure %v, want failed with the refused level and no mark.", record.GetState(), record.GetFailure())
	}
}
