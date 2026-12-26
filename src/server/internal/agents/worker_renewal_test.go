package agents

import (
	"context"
	"errors"
	"os"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func TestTeamLeadCredentialRenewal(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"message", "resume", "restart", "new login", "login then refresh", "unverified", "old profile", "stale delivery", "disabled"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f, worker, report, started := idleRegistryTeamLead(t)
			revision := uint64(7)
			binding := f.record(t, worker.ID).ModelSelection.ContinuationBinding
			rotate := func() {
				revision++
				storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=$1", revision)
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=$1,description_revision=$1", revision)
			}
			rotate()
			switch scenario {
			case "new login":
				storetest.Exec(t, f.observer, "UPDATE sign_ins SET revision=document_revision")
			case "login then refresh":
				storetest.Exec(t, f.observer, "UPDATE sign_ins SET revision=document_revision")
				rotate()
			case "unverified":
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET state='not_checked'")
			case "old profile":
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET description_revision=7")
			case "stale delivery":
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=7")
			case "disabled":
				storetest.Exec(t, f.observer, "UPDATE sign_ins SET enabled=false")
			case "resume", "restart":
				f.endAgent(t, report, false)
				if scenario == "resume" {
					if _, err := f.resume(t, worker.ID, "Continue the import."); err != nil {
						t.Fatal(err)
					}
				} else {
					f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
						_, err := f.service.resumeLocked(ctx, tx, f.connected, worker.ID, resumeRequest{automatic: true, withoutTurn: true})
						return err
					})
				}
				next := f.lastStart(t)
				if next.GetAgentId() != worker.ID || next.GetResumeSessionId() != started.SessionId ||
					next.GetResolvedPath() != started.GetWorktreePath() || storetest.Scalar[string](t, f.observer, "SELECT branch FROM agents WHERE id=$1", worker.ID) != *worker.Branch ||
					next.GetLaunchPolicy().GetPlacement().GetCredentialRevision() != revision {
					t.Fatal("The restart lost the team lead, conversation, worktree or renewed credential.")
				}
				return
			}
			err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
				_, err := f.service.testContinuation(WithModelContinuation(ctx, binding), tx, f.connected, f.leadReport.agent, worker.ID, "Continue the import.")
				return err
			})
			if scenario != "message" {
				if !errors.Is(err, modelpolicy.ErrAssignment) {
					t.Fatalf("Expected refusal, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			prompts := f.agentCommands(t, report, link.CommandPrompt)
			if len(prompts) != 1 || prompts[0].GetPrompt().StartId != worker.StartID {
				t.Fatal("Did not wake the original start exactly once.")
			}
			// The outbox rechecks even if another renewal arrived after the message was saved.
			rotate()
			checkDispatch := func(want bool) {
				t.Helper()
				f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
					ok, err := f.service.CheckCommandModel(ctx, tx, f.connected, prompts[0])
					if err == nil && ok != want {
						t.Fatalf("Dispatch allowed=%t, want %t", ok, want)
					}
					return err
				})
			}
			checkDispatch(true)
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.modelPolicy.CheckCompletion(ctx, tx, worker.ID, "")
			})
			if !proto.Equal(f.record(t, worker.ID).ModelSelection.ContinuationBinding, binding) {
				t.Fatal("A refresh replaced the original assignment.")
			}
			storetest.Exec(t, f.observer, "UPDATE sign_ins SET revision=document_revision")
			checkDispatch(false)
		})
	}
}

// The owner resumes a stopped agent. An inventory that changed for another reason, such as a usage
// window or an added model, keeps its conversation. A new login does not (issue 2558).
func TestOwnerResumeKeepsConversation(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"changed inventory", "new login"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f, worker, report, started := idleRegistryTeamLead(t)
			want := started.SessionId
			if scenario == "new login" {
				want = ""
				storetest.Exec(t, f.observer, "UPDATE sign_ins SET revision=8,document_revision=8")
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=8,description_revision=8")
			} else {
				profile := new(v1.HarnessDescription)
				if err := proto.Unmarshal(storetest.Scalar[[]byte](t, f.observer, "SELECT harness_description FROM sign_in_machines"), profile); err != nil {
					t.Fatal(err)
				}
				added := proto.CloneOf(profile.Models[0])
				added.Id, added.CanonicalModel = "claude-sonnet-5-5", proto.String("claude-sonnet-5-5")
				profile.Models = append(profile.Models, added)
				changed, err := proto.Marshal(profile)
				if err != nil {
					t.Fatal(err)
				}
				storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET harness_description=$1", changed)
			}
			f.endAgent(t, report, false)
			if _, err := f.resume(t, worker.ID, "Continue."); err != nil {
				t.Fatal(err)
			}
			next := f.lastStart(t)
			if next.GetLaunchPolicy().GetPlacement().GetInventoryRevision() == worker.Resolution.Placement.InventoryRevision {
				t.Fatal("The inventory did not change, so this case proves nothing.")
			}
			if next.GetAgentId() != worker.ID || next.GetResumeSessionId() != want {
				t.Fatalf("The resume names the session %q, want %q.", next.GetResumeSessionId(), want)
			}
		})
	}
}

// Use the production inventory and real assignment, sign-in and outbox tables.
func idleRegistryTeamLead(t *testing.T) (*workersFixture, StartedWorker, reportLead, *linkv1.AgentStarted) {
	t.Helper()
	return registryTeamLead(t, false)
}

func registryTeamLead(t *testing.T, withBoard bool) (*workersFixture, StartedWorker, reportLead, *linkv1.AgentStarted) {
	f := newWorkersFixture(t, 8)
	// Load the sign-in schema without importing the package that depends on agents.
	signIns := store.Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations(),
		signIns, harnesssettings.Migrations(), usage.Migrations()}
	if withBoard {
		parts = append(parts, board.Migrations())
	}
	if err := f.db.Migrate(t.Context(), parts...); err != nil {
		t.Fatal(err)
	}
	const model = "claude-opus-5-5"
	f.selectionDescription(t, "claude", map[string][]string{model: {"medium", "high"}}, model)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", f.connected)
	id := recordsID(t)
	profile, err := proto.Marshal(&v1.HarnessDescription{
		SignedIn: true, Levels: []v1.PermissionLevel{1, 2, 3, 4, 5},
		Models: []*v1.HarnessModel{{
			Id: model, CanonicalModel: proto.String(model),
			LaunchTiers: []v1.ModelLaunchTier{v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD},
			Efforts:     []*v1.HarnessOption{{Id: "medium"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, `INSERT INTO sign_ins(id,harness,name,position,has_token,revision,added_at,secret_changed_at,registry_id,sync_session,document_revision)
                VALUES($1,'claude','Account',0,true,5,now(),now(),'claude-acp',true,7)`, id)
	storetest.Exec(t, f.observer, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description)
                VALUES($1,'claude',$2,'works',7,7,$3)`, id, f.connected, profile)

	p := modelpolicy.New(modelpolicy.Options{
		Store: f.db, RequireRunnerPolicy: true,
		Online: func(machine string) bool { return machine == f.connected },
		ReadUsage: func(context.Context, modelpolicy.Querier, string, string, string) (modelpolicy.UsageState, bool, error) {
			return modelpolicy.UsageState{}, false, nil
		},
	})
	f.service.SetModelPolicy(p)
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: v1.AgentRole_AGENT_ROLE_TEAM_LEAD, Task: workerTestTask})
	if err != nil {
		t.Fatal(err)
	}
	report := f.workerReport(t, worker)
	started := report.started(report.run)
	started.ModelId, started.EffortId = &worker.ModelID, &worker.EffortID
	started.WorktreePath = proto.String("/workspace/worktrees/" + worker.ID)
	r := worker.Resolution
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.ApplyAgentStarted(ctx, tx, f.connected, started); err != nil {
			return err
		}
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{
			AgentId: worker.ID, StartId: worker.StartID, RunId: report.run, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: started.ObservedSelection,
		})
	})
	return f, worker, report, started
}

func TestReviewWakeSurvivesPendingRenewal(t *testing.T) {
	t.Parallel()
	f, lead, report, _ := idleRegistryTeamLead(t)
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=8")
	const text = "Deliverable 1 returned to its team for fixes."
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SendNotice(ctx, tx, f.connected, lead.ID, lead.ID, text)
	})
	waiting := func() int {
		return storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND text=$2", lead.ID, text)
	}
	if waiting() != 1 || len(f.agentCommands(t, report, link.CommandPrompt)) != 0 {
		t.Fatal("Unverified renewal lost or sent the wake")
	}
	storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=8,description_revision=8")
	for range 2 {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.sendWaitingNotices(ctx, tx, f.connected, lead.ID)
		})
	}
	prompts := f.agentCommands(t, report, link.CommandPrompt)
	if waiting() != 0 || len(prompts) != 1 || prompts[0].GetPrompt().Text != text || prompts[0].GetPrompt().StartId != lead.StartID {
		t.Fatal("Verified renewal did not deliver exactly one board notice to the original lead")
	}
}
