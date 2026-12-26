package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestMachineLoginReadinessRequiresStudioClaudeSignIn(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"claude", "codex", "antigravity"} {
		for _, studio := range []bool{false, true} {
			c := &webv1.HarnessChoice{Harness: h, Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{SignedIn: true}}}
			if studio {
				c.SignInId = proto.String(recordsID(t))
			}
			data, err := proto.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			want := h != "claude" || studio
			if got := choiceSignedIn(data); got != want {
				t.Errorf("%s Studio=%t: readiness=%t, want %t", h, studio, got, want)
			}
		}
	}
}

func TestMachineOnlyClaudeLoginCannotLaunch(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	f.service.SetSignIns(SignInHooks{})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if description, err := readStartHarnessDescription(ctx, tx, f.connected, "claude", ""); err != nil || description != nil {
			t.Fatalf("A machine-only Claude description was usable for a launch: %v, %v", description, err)
		}
		lead := recordsLead(t, f.connected)
		if err := f.service.CreateLead(ctx, tx, lead, "Goal", nil); err == nil {
			t.Error("CreateLead accepted a machine-only Claude login")
		}
		return nil
	})
	_, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE)
}

func TestMachineOnlyClaudeLoginCannotResume(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.lead(t, f.connected, "stopped", false)
	f.signedInChoice(t, lead)
	f.service.SetSignIns(SignInHooks{})
	data, err := proto.Marshal(&webv1.HarnessChoice{Harness: "claude", Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{SignedIn: true}}})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE harness_choices SET result=$2,sign_in_id=NULL WHERE machine_id=$1 AND harness='claude'", lead.machine, data); err != nil {
			return err
		}
		_, err := f.service.resumeLocked(ctx, tx, lead.machine, lead.agent, resumeRequest{})
		if err != errResumeSignedOut {
			t.Fatalf("machine-only Claude Resume returned %v, want signed-out refusal", err)
		}
		record, err := scanAgentCollectionRecord(tx.QueryRow(ctx, agentCollectionSelect+" WHERE a.id=$1", lead.agent))
		if err != nil {
			return err
		}
		if err := f.service.loadCanResume(ctx, tx, record); err != nil {
			return err
		}
		if record.CanResume {
			t.Error("machine-only Claude login enabled Resume")
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM link_commands WHERE action='start_agent'").Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("refused Resume queued %d starts", n)
		}
		return nil
	})
}
