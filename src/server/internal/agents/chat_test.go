package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func chatFixture(t *testing.T, limit uint32) (*workersFixture, string) {
	t.Helper()
	f := newWorkersFixture(t, limit)
	account, _, err := f.service.signIns.Preferred(t.Context(), nil, f.connected, "claude")
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents SET sign_in_id=$2,sign_in_revision=1,model_id='first',effort_id='first-effort' WHERE id=$1`, f.leadReport.agent, account.ID); err != nil {
			return err
		}
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, NestedHarnesses: []string{"codex"}, State: linkv1.IsolationState_ISOLATION_STATE_WORKS}, time.Now())
	})
	return f, account.ID
}

func (f *workersFixture) chatStart(t *testing.T, req *webv1.CreateChatRequest, id, opening string) (string, error) {
	t.Helper()
	var agent string
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		agent, err = f.service.StartChat(ctx, tx, id, req, opening)
		return err
	})
	return agent, err
}

func TestChatLaunchAndResume(t *testing.T) {
	for _, scope := range []webv1.ChatScope{webv1.ChatScope_CHAT_SCOPE_REPOSITORY, webv1.ChatScope_CHAT_SCOPE_PROJECT, webv1.ChatScope_CHAT_SCOPE_GLOBAL} {
		t.Run(scope.String(), func(t *testing.T) {
			f, account := chatFixture(t, 8)
			parent := f.leadReport
			req := &webv1.CreateChatRequest{Scope: scope, Text: "What are the available checks?"}
			opening := "A short brief"
			switch scope {
			case webv1.ChatScope_CHAT_SCOPE_REPOSITORY:
				storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
				req.RepositoryId = parent.repository
			case webv1.ChatScope_CHAT_SCOPE_PROJECT:
				storetest.Exec(t, f.observer, "UPDATE agents SET branch='chat-test',worktree_path='/work/chat-test' WHERE id=$1", parent.agent)
				req.ProjectId = parent.project
			default:
				req.ClientId, req.Harness, req.SignInId = f.connected, "claude", account
				opening = ""
			}
			chatID := recordsID(t)
			agent, err := f.chatStart(t, req, chatID, opening)
			if err != nil {
				t.Fatal(err)
			}
			initial := f.lastStart(t)
			if agent == parent.agent || initial.AgentId != agent || initial.OpeningTurn != 1 || initial.ResumeSessionId != nil {
				t.Fatal("a new chat must own a new thread")
			}
			expected := req.Text
			if opening != "" {
				expected = opening + "\n\n" + req.Text
			}
			if initial.Goal != expected || f.record(t, agent).ChatId != chatID {
				t.Fatal("wrong opening or chat identity")
			}
			chat := f.workerReport(t, StartedWorker{ID: agent, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", agent)})
			f.requireUserItem(t, chat, 1, 1, req.Text)
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, f.connected, chat.started(chat.run))
			})
			f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.stopIdleChat(t, agent, time.Now().Add(time.Minute))
			f.requireStops(t, chat, 1)
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, f.connected, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			if !f.record(t, agent).CanResume {
				t.Fatal("closed chat cannot be reopened")
			}
			turn, err := f.resume(t, agent, "Follow up")
			if err != nil {
				t.Fatal(err)
			}
			resumed := f.lastStart(t)
			if resumed.GetResumeSessionId() != "scripted-session" || resumed.Goal != "Follow up" || resumed.OpeningTurn != uint64(turn) {
				t.Fatal("lost the session or repeated the opening")
			}
			for _, start := range []*linkv1.StartAgent{initial, resumed} {
				if start.ChatId != chatID || start.GetSignInId() != account || start.AgentId != agent {
					t.Fatal("wrong identity")
				}
				if scope == webv1.ChatScope_CHAT_SCOPE_GLOBAL {
					if !start.GlobalChat || start.ResolvedPath != "" || start.FolderTarget != nil || start.SharedClaimAgentId != nil || start.PermissionLevel != 1 || start.ToolSet != 0 || len(start.ReadOnlyFolders) != 0 || start.GitIdentity != nil || len(start.FilesSha256) != 0 || len(start.InstructionsSha256) != 0 {
						t.Fatal("global chat gained checkout access")
					}
					continue
				}
				if start.GetSharedClaimAgentId() != parent.agent || start.GlobalChat || start.GetModelId() != "first" || start.GetEffortId() != "first-effort" || start.WorktreeBranch != nil {
					t.Fatal("lost the parent's claim or model")
				}
				if scope == webv1.ChatScope_CHAT_SCOPE_REPOSITORY {
					if start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY || start.ResolvedPath != "/checkout/"+parent.folder {
						t.Fatal("incorrect repository target")
					}
				} else if start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT || start.ResolvedPath != "/work/chat-test" {
					t.Fatal("incorrect project target")
				}
			}
		})
	}
}

func TestChatCapacityAndIsolation(t *testing.T) {
	f, account := chatFixture(t, 1)
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, ClientId: f.connected, Harness: "claude", SignInId: account, Text: "Hello"}
	if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errChatCapacity) {
		t.Fatalf("full machine got %v", err)
	}
	storetest.Exec(t, f.observer, "UPDATE machines SET runs_agents=false, runs_tests=true WHERE id=$1", f.connected)
	if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errChatMachine) {
		t.Fatalf("test-only machine got %v", err)
	}
	storetest.Exec(t, f.observer, "UPDATE machines SET runs_agents=true WHERE id=$1", f.connected)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, f.connected, &linkv1.Isolation{State: linkv1.IsolationState_ISOLATION_STATE_MISSING}, time.Now())
	})
	if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errChatIsolation) {
		t.Fatalf("missing isolation got %v", err)
	}
	if len(f.resumeStarts(t, f.connected)) != 0 {
		t.Fatal("refused start issued a command")
	}
}

// Use the production account revision and dispatch checks. The only account
// data here is a synthetic harness description. No token material is needed.
func TestChatManagedAccountDispatch(t *testing.T) {
	f, account := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations(), roles.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireClientPolicy: true}))
	f.service.SetRoles(&roles.Library{})
	storetest.Exec(t, f.observer, `CREATE TABLE sign_ins(id text PRIMARY KEY, harness text, enabled boolean, document_revision bigint, sync_session boolean);
 CREATE TABLE sign_in_machines(sign_in_id text,machine_id text,state text,session_revision bigint,description_revision bigint,harness_description bytea)`)
	desc, err := proto.Marshal(&webv1.HarnessDescription{AdapterVersion: "test", SignedIn: true, Modes: []*webv1.HarnessOption{{Id: "auto"}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "INSERT INTO sign_ins VALUES ($1,'claude',true,1,true)", account)
	storetest.Exec(t, f.observer, "INSERT INTO sign_in_machines VALUES ($1,$2,'works',1,1,$3)", account, f.connected, desc)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=2 WHERE machine_id=$1", f.connected)
	storetest.Exec(t, f.observer, "UPDATE agents SET owner_harness_default=true WHERE id=$1", f.leadReport.agent)
	for _, req := range []*webv1.CreateChatRequest{
		{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, ClientId: f.connected, Harness: "claude", SignInId: account, Text: "Help with Studio."},
		{Scope: webv1.ChatScope_CHAT_SCOPE_PROJECT, ProjectId: f.leadReport.project, Text: "Explain the tests."},
	} {
		chatID := recordsID(t)
		id, err := f.chatStart(t, req, chatID, "")
		if err != nil {
			t.Fatal(err)
		}
		start := f.lastStart(t)
		check := func(allowed bool) {
			t.Helper()
			cmd := &linkv1.Command{Id: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id), Action: &linkv1.Command_StartAgent{StartAgent: start}}
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				ok, err := f.service.CheckCommandModel(ctx, tx, f.connected, cmd)
				if err == nil && ok != allowed {
					t.Errorf("dispatch allowed = %t, expected %t", ok, allowed)
				}
				return err
			})
		}
		if start.OwnerAccountRevision != 1 || start.ModelId != nil || start.EffortId != nil || (len(start.InstructionsSha256) == 0) != start.GlobalChat {
			t.Fatal("wrong start authority or instructions")
		}
		check(true)
		start.ChatId = recordsID(t)
		check(false)
		start.ChatId = chatID
		storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=2")
		check(false)
		storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=1")
		chat := f.workerReport(t, StartedWorker{ID: id, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id)})
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, f.connected, chat.started(chat.run))
		})
		f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.stopIdleChat(t, id, time.Now().Add(time.Minute))
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		if _, err = f.resume(t, id, "Continue."); err != nil {
			t.Fatal(err)
		}
		start = f.lastStart(t)
		if start.GetResumeSessionId() != "scripted-session" || start.ChatId != chatID || start.GetSignInId() != account {
			t.Fatal("reopened a different session")
		}
		check(true)
	}
}

func TestChatScopeBoundaries(t *testing.T) {
	f, account := chatFixture(t, 4)
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, ClientId: f.connected, Harness: "claude", SignInId: account, Text: "Hello", ProjectId: f.leadReport.project}
	if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errGlobalChatAction) {
		t.Fatalf("global with project got %v", err)
	}
	req.ProjectId = ""
	id, err := f.chatStart(t, req, recordsID(t), "")
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.setAgentLevel(ctx, tx, id, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); !errors.Is(err, errGlobalChatAction) {
			t.Errorf("elevation got %v", err)
		}
		if err := f.service.setAgentChoices(ctx, tx, id, "second", nil); !errors.Is(err, errChoiceUnavailable) {
			t.Errorf("model change got %v", err)
		}
		return nil
	})
	for _, msg := range []*webv1.SendMessageRequest{
		{AgentId: id, Text: "File", AttachmentIds: []string{recordsID(t)}},
		{AgentId: id, Text: "Task", References: []*webv1.MessageReference{{Target: &webv1.MessageReference_StatementNumber{StatementNumber: 1}}}},
	} {
		_, err := callAction(t, f.actionsFixture, f.client.SendMessage, msg, actionKey(t))
		requireActionRefusal(t, err, connect.CodeFailedPrecondition, errGlobalChatAction.Error())
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET chat_retired=true WHERE id=$1", id)
	if _, err := f.resume(t, id, "Continue"); !errors.Is(err, errResumeTransferred) {
		t.Fatalf("retired chat got %v", err)
	}
}

// The inventory is synthetic. A chat gets a fresh policy assignment even when
// the parent predates the policy, and the replacement must keep the same model.
func TestChatGovernedProject(t *testing.T) {
	f, _ := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	const model = "gpt-6.1-sol"
	f.selectionDescription(t, "codex", map[string][]string{model: {"medium"}}, model)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=2 WHERE machine_id=$1", f.connected)
	storetest.Exec(t, f.observer, "UPDATE agents SET harness='codex', permission_level=1, sign_in_id=NULL, sign_in_revision=NULL, model_id=$2, effort_id='medium' WHERE id=$1", f.leadReport.agent, model)
	placement := md.Placement{
		MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 1,
		Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
		Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: []string{"medium"}, Tiers: []string{"standard"}}},
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{
		Store: f.db, RequireClientPolicy: true,
		Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
			return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{placement}}, nil
		},
	}))
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_PROJECT, ProjectId: f.leadReport.project, Text: "Explain the tests."}
	id, err := f.chatStart(t, req, recordsID(t), "Project brief.")
	if err != nil {
		t.Fatal(err)
	}
	initial := f.lastStart(t)
	r := f.record(t, id).GetModelSelection().GetRequested()
	if r == nil || initial.GetLaunchPolicy().GetResolutionId() != r.Id || initial.GetModelId() != model || initial.GetEffortId() != "medium" {
		t.Fatal("missing the project's model or a fresh assignment")
	}
	chat := f.workerReport(t, StartedWorker{ID: id, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id)})
	started := chat.started(chat.run)
	started.ModelId, started.EffortId = initial.ModelId, initial.EffortId
	started.ObservedSelection = &webv1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, started)
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.connected, &linkv1.TurnEnded{
			AgentId: id, StartId: chat.start, RunId: chat.run, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: started.ObservedSelection,
		})
	})
	f.stopIdleChat(t, id, time.Now().Add(time.Minute))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if _, err := f.resume(t, id, "Continue."); err != nil {
		t.Fatal(err)
	}
	resumed := f.lastStart(t)
	if resumed.GetResumeSessionId() != "scripted-session" || resumed.GetModelId() != model || resumed.LaunchPolicy == nil || resumed.LaunchPolicy.ResolutionId == r.Id {
		t.Fatal("the chat needs both its saved session and new launch authority")
	}
}
