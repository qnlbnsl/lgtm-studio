package agents

import (
	"context"
	"errors"
	"os"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestGovernedModeChangePreservesSessionAuthority(t *testing.T) {
	for _, target := range []v1.RunMode{modeInteractive, modeACP} {
		for _, change := range []string{"same-credential", "changed-inventory", "changed-credential", "idle-renewal", "idle-other-account", "active-renewal", "active-other-account", "queued-restart"} {
			t.Run(target.String()+"/"+change, func(t *testing.T) {
				f, _, lead := newInteractiveAgent(t)
				// Sign-ins imports Agents. Load its schema directly so this fixture
				// can exercise account-specific profile reads without an import cycle.
				signIns := store.Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}
				if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), terminals.Migrations(), settings.Migrations(), modelpolicy.Migrations(), signIns); err != nil {
					t.Fatal(err)
				}
				storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", lead.machine)
				credentialRevision := uint64(1)
				inventoryRevision := "snapshot"
				signInID := storetest.Scalar[string](t, f.observer, "SELECT sign_in_id FROM agents WHERE id=$1", lead.agent)
				p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireClientPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
					inv := modelpolicy.Inventory{Revision: inventoryRevision}
					for _, mode := range []string{"acp", "interactive"} {
						inv.Placements = append(inv.Placements, md.Placement{MachineID: lead.machine, SignInID: signInID, CredentialRevision: credentialRevision, InventoryRevision: inventoryRevision, Harness: "claude", RunMode: mode, EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-opus-5-5", Canonical: "claude-opus-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}})
					}
					return inv, nil
				}})
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					if err := f.projects.ReleaseLeadFolder(ctx, tx, lead.agent, nil); err != nil {
						return err
					}
					return projects.RemoveFolderHold(ctx, tx, lead.agent, lead.start)
				})
				f.service.SetModelPolicy(p)
				var original *v1.ModelResolution
				initial := modeACP
				if target == modeACP {
					initial = modeInteractive
				}
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					req, err := modelpolicy.WorkRequest(v1.AgentRole_AGENT_ROLE_PROJECT_LEAD, v1.ModelWorkArea_MODEL_WORK_AREA_NONE, 0, nil)
					if err != nil {
						return err
					}
					req.ProjectID, req.TargetMachine = lead.project, lead.machine
					if initial == modeInteractive {
						req.RunMode = "interactive"
					}
					original, err = p.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{Request: req, AssignmentID: lead.agent, LaunchID: lead.start})
					if err != nil {
						return err
					}
					if err = p.BindAssignment(ctx, tx, lead.agent, lead.start, original); err != nil {
						return err
					}
					_, err = tx.Exec(ctx, "UPDATE agents SET model_id=$2,effort_id=$3,run_mode=$4,start_mode=$4 WHERE id=$1", lead.agent, original.Selection.ModelId, original.Selection.EffortId, initial)
					return err
				})
				if change == "queued-restart" {
					testGovernedRestartQueue(t, f, lead)
					return
				}
				storetest.Exec(t, f.observer, "UPDATE agents SET state='idle',active_turn=NULL,holds_folder=false,writer_closed=true WHERE id=$1", lead.agent)
				if change == "changed-credential" {
					credentialRevision++
				}
				if change == "changed-inventory" {
					inventoryRevision = "refreshed-snapshot"
				}
				idle := change == "idle-renewal" || change == "idle-other-account"
				if idle || change == "active-renewal" || change == "active-other-account" {
					credentialRevision++
					inventoryRevision = "updated"
					otherAccount := change == "idle-other-account" || change == "active-other-account"
					if otherAccount {
						signInID = recordsID(t)
					}
					storetest.Exec(t, f.observer, "UPDATE agents SET state='stopped' WHERE id=$1", lead.agent)
					err := f.write(t, lead.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
						_, err := f.service.resumeLocked(ctx, tx, lead.machine, lead.agent, resumeRequest{automatic: true, withoutTurn: idle})
						return err
					})
					starts := f.resumeStarts(t, lead.machine)
					if otherAccount {
						if !errors.Is(err, errResumeSessionChanged) || len(starts) != 0 || !storetest.Scalar[bool](t, f.observer, "SELECT session_id='scripted-session' FROM agents WHERE id=$1", lead.agent) {
							t.Fatalf("An incompatible restart must preserve the saved session without dispatch: %v", err)
						}
						return
					}
					if err != nil || len(starts) != 1 {
						t.Fatalf("Expected one restart, got %d: %v", len(starts), err)
					}
					start := starts[0].GetStartAgent()
					if start.GetResumeSessionId() != "scripted-session" || start.GetSignInId() != signInID {
						t.Fatal("The restart dropped the session or changed its account")
					}
					if idle && (start.GetOpeningTurn() != 0 || start.GetGoal() != "") {
						t.Fatal("The idle renewal replayed a prompt")
					}
					if !idle && (start.GetOpeningTurn() == 0 || start.GetGoal() != restartMessage) {
						t.Fatal("The interrupted turn did not resume with the restart message")
					}
					return
				}
				err := f.write(t, lead.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
					_, err := f.service.resumeLocked(ctx, tx, lead.machine, lead.agent, resumeRequest{handoffMode: &target})
					return err
				})
				if change == "changed-credential" {
					if !errors.Is(err, errModeSession) || len(f.resumeStarts(t, lead.machine)) != 0 {
						t.Fatalf("A credential replacement must refuse the old session: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("A run-mode change with the same credential must retain its session: %v", err)
				}
				starts := f.resumeStarts(t, lead.machine)
				if len(starts) != 1 {
					t.Fatalf("Queued %d replacements, want one", len(starts))
				}
				start := starts[0].GetStartAgent()
				if start.GetResumeSessionId() != "scripted-session" || start.GetOpeningTurn() != 0 || start.GetGoal() != "" || start.GetLaunchPolicy().GetResolutionId() == original.Id || (start.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE) != (target == modeInteractive) {
					t.Fatalf("The handoff must bind a fresh resolution to the same idle session in the requested mode: %v", start)
				}
			})
		}
	}
}

func testGovernedRestartQueue(t *testing.T, f interactiveActionsFixture, lead reportLead) {
	t.Helper()
	var owner, notice DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		owner, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, survivalWaitingMessage)
		if err != nil {
			return err
		}
		// A notice queued for the previous assignment cannot follow the owner into the new start.
		notice, err = queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start},
			MessageOrigin{Kind: v1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, "Previous assignment only.")
		if err != nil {
			return err
		}
		return settleLeadState(ctx, tx, lead.agent, "failed", "machine_restarted", false, false, false,
			int64(owner.Turn), v1.ThreadNoteKind_THREAD_NOTE_KIND_MACHINE_RESTARTED, "")
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.resumeMarkedAgents(ctx, tx, lead.machine)
	})
	starts := f.resumeStarts(t, lead.machine)
	if len(starts) != 1 {
		t.Fatalf("Got %d automatic starts, want one.", len(starts))
	}
	start := starts[0].GetStartAgent()
	want := restartMessage + "\n\n" + repeatLine + "\n" + survivalWaitingMessage
	if start.GetResumeSessionId() != "scripted-session" || start.GetLaunchPolicy() == nil || start.GetGoal() != want {
		t.Fatalf("The governed restart did not carry the owner's message into the saved session: %v", start)
	}
	for item, want := range map[uint64]string{owner.Item: "sent", notice.Item: "not_delivered"} {
		if got := storetest.Scalar[string](t, f.observer, "SELECT delivery FROM thread_items WHERE agent_id=$1 AND number=$2", lead.agent, item); got != want {
			t.Errorf("Item %d has delivery %q, want %q.", item, got, want)
		}
	}
	if storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id=$1", lead.agent) != 0 {
		t.Fatal("The restart left a carried or retired message in the queue.")
	}
}
