package agents

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestGovernedModeChangePreservesSessionAuthority(t *testing.T) {
	t.Parallel()
	for _, target := range []v1.RunMode{modeInteractive, modeACP} {
		for _, change := range []string{
			"same-credential", "changed-inventory", "changed-credential", "idle-renewal", "idle-other-account",
			"active-renewal", "active-other-account", "queued-restart",
			"crash", "crash-other-account", "crash-other-start", "manual-after-crash",
		} {
			t.Run(target.String()+"/"+change, func(t *testing.T) {
				t.Parallel()
				f, _, lead := newInteractiveAgent(t)
				// Sign-ins imports Agents. Load its schema directly so this fixture
				// can exercise account-specific profile reads without an import cycle.
				signIns := store.Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}
				if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), terminals.Migrations(), settings.Migrations(), modelpolicy.Migrations(), signIns); err != nil {
					t.Fatal(err)
				}
				storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", lead.machine)
				credentialRevision := uint64(1)
				inventoryRevision := "snapshot"
				signInID := storetest.Scalar[string](t, f.observer, "SELECT sign_in_id FROM agents WHERE id=$1", lead.agent)
				p := modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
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
				switch change {
				case "queued-restart":
					testGovernedRestartQueue(t, f, lead)
					return
				case "crash", "crash-other-account", "crash-other-start", "manual-after-crash":
					if change == "crash-other-account" {
						signInID = recordsID(t)
					}
					testGovernedCrashQueue(t, f, lead, change)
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

func testGovernedCrashQueue(t *testing.T, f interactiveActionsFixture, lead reportLead, change string) {
	t.Helper()
	request, staleRequest, olderStart := recordsID(t), recordsID(t), recordsID(t)
	var owner, answer, stale, notice, exhausted DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		owner, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, survivalWaitingMessage)
		if err != nil {
			return err
		}
		if _, err = AppendRequestItem(ctx, tx, lead.agent, int64(owner.Turn), request); err != nil {
			return err
		}
		reply := ownerMessage
		reply.answeredRequestID = request
		answer, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, reply, "Proceed.")
		if err != nil {
			return err
		}
		exhausted, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, "Already sent at the limit.")
		if err != nil {
			return err
		}
		// Both prompts lack receipts. The crash uses up the last send of one of them.
		if _, err = tx.Exec(ctx, `
UPDATE agent_waiting_messages SET dispatched=true, sends=CASE WHEN item=$2 THEN 2 ELSE $4::smallint END
WHERE agent_id=$1 AND item IN ($2,$3)`, lead.agent, answer.Item, exhausted.Item, messageSendLimit); err != nil {
			return err
		}
		reply.answeredRequestID = staleRequest
		stale, err = queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &olderStart}, reply, "An older answer.")
		if err != nil {
			return err
		}
		notice, err = queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start},
			MessageOrigin{Kind: v1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, "Previous assignment only.")
		if err != nil {
			return err
		}
		// Exercise the watch with messages still waiting when it examines the failed start.
		return settleLeadState(ctx, tx, lead.agent, "failed", "process_ended", false, false, true,
			int64(owner.Turn), v1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, "")
	})
	if change == "crash-other-start" {
		storetest.Exec(t, f.observer, "UPDATE model_policy_assignments SET start_id=$2 WHERE agent_id=$1", lead.agent, olderStart)
	}
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if change == "manual-after-crash" {
			_, err := f.service.resumeLocked(ctx, tx, lead.machine, lead.agent, resumeRequest{})
			return err
		}
		return f.service.watchCrashes(ctx, tx, lead.machine, now, stallRules{crashRestarts: 1})
	})
	if change == "crash-other-account" || change == "crash-other-start" {
		if len(f.resumeStarts(t, lead.machine)) != 0 || !storetest.Scalar[bool](t, f.observer, `
SELECT start_id=$2 AND session_id='scripted-session' AND state='failed'
    AND EXISTS (SELECT FROM agent_crash_restarts WHERE agent_id=$1 AND failed_start_id=$2 AND resumed_start_id IS NULL)
FROM agents WHERE id=$1`, lead.agent, lead.start) {
			t.Fatal("The watch did not refuse the changed authority and preserve the original session.")
		}
		return
	}
	next, start := interactiveStart(t, f, lead, 1)
	if start.GetResumeSessionId() != "scripted-session" || start.GetLaunchPolicy() == nil || next.start == lead.start {
		t.Fatal("Expected a new governed start on the saved session.")
	}
	if change == "manual-after-crash" {
		if start.GetGoal() != carryOnMessage+"\n\n"+repeatLine+"\n"+survivalWaitingMessage {
			t.Fatalf("The manual resume opened with %q instead of carrying the owner's message.", start.GetGoal())
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 2 AND bool_and(w.start_id=$2 AND t.start_id=$2 AND t.delivery='sent' AND w.dispatched = (w.item=$3))
    AND bool_or(w.item=$3 AND w.opening=$5) AND bool_or(w.item=$4 AND w.opening IS NULL)
FROM agent_waiting_messages w JOIN thread_items t ON t.agent_id=w.agent_id AND t.number=w.item
WHERE w.agent_id=$1`, lead.agent, next.start, owner.Item, answer.Item, int64(start.GetOpeningTurn())) {
			t.Fatal("The new start does not carry the message, or the answer does not wait behind it.")
		}
	} else {
		if start.GetGoal() != crashRestartMessage {
			t.Fatal("The crash opening must contain only the crash message.")
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 2 AND bool_and(w.start_id=$2 AND t.start_id=$2 AND t.delivery='sent' AND NOT w.dispatched)
    AND bool_or(w.item=$3 AND w.sends=1)
    AND bool_or(w.item=$4 AND w.sends=2 AND t.answered_request_id=$5)
FROM agent_waiting_messages w JOIN thread_items t ON t.agent_id=w.agent_id AND t.number=w.item
WHERE w.agent_id=$1`, lead.agent, next.start, owner.Item, answer.Item, request) {
			t.Fatal("The new writer did not inherit just the owner's two pending items and their send counts.")
		}
	}
	for item, reason := range map[uint64]v1.MessageUndeliveredReason{
		stale.Item: undeliveredReplaced, notice.Item: undeliveredReplaced, exhausted.Item: undeliveredSendLimit,
	} {
		if !storetest.Scalar[bool](t, f.observer, `
SELECT delivery='not_delivered' AND undelivered_reason=$3 AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id=$1 AND item=$2)
FROM thread_items WHERE agent_id=$1 AND number=$2`, lead.agent, item, reason) {
			t.Errorf("Item %d was not given up with the reason %v.", item, reason)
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
	if !storetest.Scalar[bool](t, f.observer, "SELECT count(*) = 1 AND bool_and(item=$2 AND opening=$3) FROM agent_waiting_messages WHERE agent_id=$1",
		lead.agent, owner.Item, start.GetOpeningTurn()) {
		t.Fatal("The queue must hold only the carried message until the start has it.")
	}
}
