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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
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
	t.Parallel()
	for _, scope := range []webv1.ChatScope{webv1.ChatScope_CHAT_SCOPE_REPOSITORY, webv1.ChatScope_CHAT_SCOPE_PROJECT, webv1.ChatScope_CHAT_SCOPE_GLOBAL} {
		t.Run(scope.String(), func(t *testing.T) {
			t.Parallel()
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
				req.RunnerId, req.Harness, req.SignInId = f.connected, "claude", account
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
	t.Parallel()
	f, account := chatFixture(t, 1)
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, RunnerId: f.connected, Harness: "claude", SignInId: account, Text: "Hello"}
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
	t.Parallel()
	for _, scope := range []webv1.ChatScope{webv1.ChatScope_CHAT_SCOPE_GLOBAL, webv1.ChatScope_CHAT_SCOPE_PROJECT, webv1.ChatScope_CHAT_SCOPE_REPOSITORY} {
		t.Run(scope.String(), func(t *testing.T) {
			t.Parallel()
			testOwnerDefaultChat(t, scope, "", false)
		})
		t.Run(scope.String()+"_explicit", func(t *testing.T) {
			t.Parallel()
			testOwnerDefaultChat(t, scope, "live", false)
		})
		t.Run(scope.String()+"_catalog_name", func(t *testing.T) {
			t.Parallel()
			testOwnerDefaultChat(t, scope, "claude-opus-5-6", false)
		})
	}
}

func TestStudioWorkspaceChat(t *testing.T) {
	t.Parallel()
	testOwnerDefaultChat(t, webv1.ChatScope_CHAT_SCOPE_REPOSITORY, "live", true)
}

// The account of the test offers the model claude-opus-5-6 of the catalog under the name opus only.
func testOwnerDefaultChat(t *testing.T, scope webv1.ChatScope, chosen string, workspace bool) {
	t.Helper()
	f, account := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations(), roles.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true}))
	f.service.SetRoles(&roles.Library{})
	storetest.Exec(t, f.observer, `CREATE TABLE sign_ins(id text PRIMARY KEY, harness text, enabled boolean, document_revision bigint, sync_session boolean);
 CREATE TABLE sign_in_machines(sign_in_id text,machine_id text,state text,session_revision bigint,description_revision bigint,harness_description bytea)`)
	efforts := []*webv1.HarnessOption{{Id: "high"}}
	desc, err := proto.Marshal(&webv1.HarnessDescription{AdapterVersion: "0.119.2", SignedIn: true, Models: []*webv1.HarnessModel{{Id: "live", Efforts: efforts}, {Id: "opus", Efforts: efforts}, {Id: "other"}}, Modes: []*webv1.HarnessOption{{Id: "auto"}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "INSERT INTO sign_ins VALUES ($1,'claude',true,1,true)", account)
	storetest.Exec(t, f.observer, "INSERT INTO sign_in_machines VALUES ($1,$2,'works',1,1,$3)", account, f.connected, desc)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=2 WHERE machine_id=$1", f.connected)
	storetest.Exec(t, f.observer, "UPDATE agents SET owner_harness_default=true WHERE id=$1", f.leadReport.agent)
	revision := int64(1)
	f.service.signIns.Usable = func(_ context.Context, _ machines.Querier, machine, harness, wanted string) (SignInChoice, bool, error) {
		return SignInChoice{ID: account, Revision: revision}, machine == f.connected && harness == "claude" && wanted == account, nil
	}
	req := &webv1.CreateChatRequest{Scope: scope, Text: "Explain the tests."}
	switch scope {
	case webv1.ChatScope_CHAT_SCOPE_GLOBAL:
		req.RunnerId, req.Harness, req.SignInId = f.connected, "claude", account
	case webv1.ChatScope_CHAT_SCOPE_PROJECT:
		req.ProjectId = f.leadReport.project
	case webv1.ChatScope_CHAT_SCOPE_REPOSITORY:
		storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", f.leadReport.project)
		req.RepositoryId = f.leadReport.repository
	}
	if workspace {
		req.StudioWorkspace, req.Harness, req.SignInId = true, "claude", account
		req.RunnerId = recordsID(t)
		if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errChatParent) {
			t.Fatalf("wrong machine: %v", err)
		}
		req.RunnerId = f.connected
		storetest.Exec(t, f.observer, "UPDATE agents SET permission_level=1 WHERE id=$1", f.leadReport.agent)
		if _, err := f.chatStart(t, req, recordsID(t), ""); !errors.Is(err, errChatParent) {
			t.Fatalf("read-only lead: %v", err)
		}
		storetest.Exec(t, f.observer, "UPDATE agents SET permission_level=4, harness='codex' WHERE id=$1", f.leadReport.agent)
	}
	var model, effort string
	if chosen != "" {
		model, effort = chosen, "high"
		storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=3 WHERE machine_id=$1", f.connected)
		if workspace || scope == webv1.ChatScope_CHAT_SCOPE_GLOBAL {
			req.ModelId, req.EffortId = model, effort
		} else {
			storetest.Exec(t, f.observer, "UPDATE agents SET owner_model_id=$2, owner_effort_id=$3 WHERE id=$1", f.leadReport.agent, model, effort)
		}
		if chosen == "claude-opus-5-6" {
			model = "opus"
		}
	}
	chatID := recordsID(t)
	if chosen != "" {
		// The refusal keeps its sentence when the write of the chat is undone.
		none, err := proto.Marshal(&webv1.HarnessDescription{SignedIn: true})
		if err != nil {
			t.Fatal(err)
		}
		storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET harness_description=$1", none)
		if _, err := f.chatStart(t, req, chatID, ""); err != projects.ErrLeadChoiceUnavailable {
			t.Fatalf("The chat without its model got %v.", err)
		}
		storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET harness_description=$1", desc)
	}
	id, err := f.chatStart(t, req, chatID, "")
	if err != nil {
		t.Fatal(err)
	}
	start := f.lastStart(t)
	if workspace && (start.GlobalChat || start.Harness != "claude" || start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW || start.GetResolvedPath() == "") {
		t.Fatal("wrong workspace start", start)
	}
	check := func(allowed bool) {
		t.Helper()
		// The owner selected the harness default. Neither a first start nor a
		// resume may invent a governed assignment from today's defaults.
		if allowed && (start.LaunchPolicy != nil || !storetest.Scalar[bool](t, f.observer, `SELECT owner_harness_default
                AND NOT EXISTS (SELECT 1 FROM model_policy_assignments WHERE agent_id=$1)
                AND NOT EXISTS (SELECT 1 FROM model_policy_agent_selections WHERE agent_id=$1)
                FROM agents WHERE id=$1`, id)) {
			t.Fatal("the harness default was replaced by a model assignment")
		}
		cmd := &linkv1.Command{Id: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id), Action: &linkv1.Command_StartAgent{StartAgent: start}}
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			ok, err := f.service.CheckCommandModel(ctx, tx, f.connected, cmd)
			if err == nil && ok != allowed {
				t.Errorf("dispatch allowed = %t, expected %t", ok, allowed)
			}
			return err
		})
	}
	if start.OwnerAccountRevision != uint64(revision) || start.GetModelId() != model || start.GetEffortId() != effort || (len(start.InstructionsSha256) == 0) != start.GlobalChat {
		t.Fatal("wrong start authority or instructions")
	}
	check(true)
	keepsChoice := func() {
		t.Helper()
		// The short name belongs to one version of the adapter. The agent keeps the owner's name.
		if got := storetest.Scalar[string](t, f.observer, "SELECT coalesce(model_id,'')||' '||coalesce(owner_model_id,'') FROM agents WHERE id=$1", id); got != model+" "+chosen {
			t.Fatalf("The agent keeps the models %q.", got)
		}
	}
	keepsChoice()
	// describe names the adapter whose list the account reported last.
	describe := func(version string) {
		t.Helper()
		data, err := proto.Marshal(&webv1.HarnessDescription{AdapterVersion: version, SignedIn: true, Models: []*webv1.HarnessModel{{Id: "live", Efforts: efforts}, {Id: "opus", Efforts: efforts}, {Id: "other"}}, Modes: []*webv1.HarnessOption{{Id: "auto"}}})
		if err != nil {
			t.Fatal(err)
		}
		storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET harness_description=$1", data)
	}
	if model != chosen {
		// The other version means an earlier model by the same short name.
		describe("0.113.0")
		check(false)
		describe("0.119.2")
	}
	oldModel := start.ModelId
	start.ModelId = proto.String("other")
	check(false)
	start.ModelId = oldModel
	start.ChatId = recordsID(t)
	check(false)
	start.ChatId = chatID
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=document_revision+1")
	check(false)
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=document_revision-1")
	chat := f.workerReport(t, StartedWorker{ID: id, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id)})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, chat.started(chat.run))
	})
	f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.stopIdleChat(t, id, time.Now().Add(time.Minute))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	// A new credential is not enough until the machine verifies that revision.
	revision++
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=$1", revision)
	if _, err = f.resume(t, id, "Too early."); !errors.Is(err, errResumeSignedOut) {
		t.Fatalf("stale sign-in description got %v", err)
	}
	storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=$1, description_revision=$1", revision)
	if model != chosen {
		describe("0.113.0")
		if _, err = f.resume(t, id, "Continue."); !errors.Is(err, projects.ErrLeadChoiceUnavailable) {
			t.Fatalf("The earlier model of the same short name got %v.", err)
		}
		describe("0.119.2")
	}
	if _, err = f.resume(t, id, "Continue."); err != nil {
		t.Fatal(err)
	}
	start = f.lastStart(t)
	if start.GetModelId() != model || start.GetEffortId() != effort || start.OwnerAccountRevision != uint64(revision) || start.GetResumeSessionId() != "scripted-session" || start.ChatId != chatID || start.GetSignInId() != account {
		t.Fatal("reopened a different session")
	}
	check(true)
	keepsChoice()
}

// A first agent that waited for its start names the model as the account offers it, and keeps the
// owner's name. A change of the effort alone keeps that name too, and a change of the model does not.
func TestOwnerDefaultLeadNamesTheModelOfTheAccount(t *testing.T) {
	t.Parallel()
	f, account := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations(), roles.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true}))
	storetest.Exec(t, f.observer, `CREATE TABLE sign_ins(id text PRIMARY KEY, harness text, enabled boolean, document_revision bigint, sync_session boolean);
 CREATE TABLE sign_in_machines(sign_in_id text,machine_id text,state text,session_revision bigint,description_revision bigint,harness_description bytea)`)
	efforts := []*webv1.HarnessOption{{Id: "high"}}
	desc, err := proto.Marshal(&webv1.HarnessDescription{AdapterVersion: "0.119.2", SignedIn: true, Models: []*webv1.HarnessModel{{Id: "opus", Efforts: efforts}, {Id: "sonnet", Efforts: efforts}}, Modes: []*webv1.HarnessOption{{Id: "auto"}}})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "INSERT INTO sign_ins VALUES ($1,'claude',true,1,true)", account)
	storetest.Exec(t, f.observer, "INSERT INTO sign_in_machines VALUES ($1,$2,'works',1,1,$3)", account, f.connected, desc)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=3 WHERE machine_id=$1", f.connected)
	f.service.signIns.Usable = func(context.Context, machines.Querier, string, string, string) (SignInChoice, bool, error) {
		return SignInChoice{ID: account, Revision: 1}, true, nil
	}
	lead := f.leadReport.agent
	names := func() string {
		return storetest.Scalar[string](t, f.observer, "SELECT model_id||' '||owner_model_id FROM agents WHERE id=$1", lead)
	}
	storetest.Exec(t, f.observer, `UPDATE agents SET harness='claude', sign_in_id=$2, owner_harness_default=true, model_id='claude-opus-5-6', owner_model_id='claude-opus-5-6',
 effort_id='high', owner_effort_id='high', state='starting', start_id=NULL, active_turn=NULL WHERE id=$1`, lead, account)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		ready, owner, err := f.service.RefreshWaitingLead(ctx, tx, lead)
		if err == nil && (!owner || ready.GetModelId() != "opus") {
			t.Errorf("The waiting agent starts with %q.", ready.GetModelId())
		}
		return err
	})
	if got := names(); got != "opus claude-opus-5-6" {
		t.Fatalf("The waiting agent keeps %q.", got)
	}
	// Two other accounts work as well. The account of the last start does not offer the owner's model,
	// so the lead takes the one that offers it by its short name.
	other, err := proto.Marshal(&webv1.HarnessDescription{AdapterVersion: "0.119.2", SignedIn: true, Models: []*webv1.HarnessModel{{Id: "sonnet", Efforts: efforts}}, Modes: []*webv1.HarnessOption{{Id: "auto"}}})
	if err != nil {
		t.Fatal(err)
	}
	last, preferred := recordsID(t), recordsID(t)
	for _, id := range []string{last, preferred} {
		storetest.Exec(t, f.observer, "INSERT INTO sign_ins VALUES ($1,'claude',true,1,true)", id)
		storetest.Exec(t, f.observer, "INSERT INTO sign_in_machines VALUES ($1,$2,'works',1,1,$3)", id, f.connected, other)
	}
	f.service.signIns.Usable = func(_ context.Context, _ machines.Querier, _, _, id string) (SignInChoice, bool, error) {
		return SignInChoice{ID: id, Revision: 1}, true, nil
	}
	f.service.signIns.Preferred = func(context.Context, machines.Querier, string, string) (SignInChoice, bool, error) {
		return SignInChoice{ID: preferred, Revision: 1}, true, nil
	}
	f.service.signIns.Candidates = func(context.Context, machines.Querier, string, string) ([]SignInChoice, error) {
		return []SignInChoice{{ID: last, Revision: 1}, {ID: preferred, Revision: 1}, {ID: account, Revision: 1}}, nil
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$2 WHERE id=$1", lead, last)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		ready, _, err := f.service.RefreshWaitingLead(ctx, tx, lead)
		if err != nil || ready.GetSignInId() != account || ready.GetModelId() != "opus" {
			t.Errorf("The agent takes the account %q with %q: %v", ready.GetSignInId(), ready.GetModelId(), err)
			return nil
		}
		return nil
	})
	storetest.Exec(t, f.observer, "UPDATE agents SET state='stopped' WHERE id=$1", lead)
	for _, change := range []struct{ model, keeps string }{{"opus", "opus claude-opus-5-6"}, {"sonnet", "sonnet sonnet"}} {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.setAgentChoices(ctx, tx, lead, change.model, new("high"))
		})
		if got := names(); got != change.keeps {
			t.Fatalf("The agent changed to %s keeps %q.", change.model, got)
		}
	}
}

func TestChatScopeBoundaries(t *testing.T) {
	t.Parallel()
	f, account := chatFixture(t, 4)
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, RunnerId: f.connected, Harness: "claude", SignInId: account, Text: "Hello", ProjectId: f.leadReport.project}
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
	t.Parallel()
	testGovernedChatResume(t, false)
}

func TestChatGovernedRepositoryReauthentication(t *testing.T) {
	t.Parallel()
	testGovernedChatResume(t, true)
}

func testGovernedChatResume(t *testing.T, managed bool) {
	t.Helper()
	f, namedAccount := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	harness, model := "codex", "gpt-6.1-sol"
	const alternate = "claude-sonnet-5-5"
	if managed {
		harness, model = "claude", "claude-opus-5-5"
	}
	f.selectionDescription(t, harness, map[string][]string{model: {"medium", "high"}}, model)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET start_agent_policy_version=2 WHERE machine_id=$1", f.connected)
	storetest.Exec(t, f.observer, "UPDATE agents SET harness=$3, permission_level=1, sign_in_id=NULL, sign_in_revision=NULL, model_id=$2, effort_id='medium' WHERE id=$1", f.leadReport.agent, model, harness)
	placement := md.Placement{
		MachineID: f.connected, SignInID: "local:" + f.connected + ":codex", CredentialRevision: 2, InventoryRevision: "snapshot",
		Harness: harness, RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
		Models: []md.AdvertisedModel{
			{ModelID: model, Canonical: model, Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
		},
	}
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_PROJECT, ProjectId: f.leadReport.project, Text: "Explain the tests."}
	if managed {
		req.Scope, req.ProjectId, req.RepositoryId = webv1.ChatScope_CHAT_SCOPE_REPOSITORY, "", f.leadReport.repository
		placement.SignInID = namedAccount
		placement.Models = append(placement.Models, md.AdvertisedModel{ModelID: alternate, Canonical: alternate, Efforts: []string{"medium"}, Tiers: []string{"standard"}})
		storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", f.leadReport.project)
		storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$2, sign_in_revision=2 WHERE id=$1", f.leadReport.agent, placement.SignInID)
		storetest.Exec(t, f.observer, "CREATE TABLE sign_in_machines(sign_in_id text,machine_id text,harness text,state text,harness_description bytea)")
	}
	list, err := selection.ShippedModelList()
	if err != nil {
		t.Fatal(err)
	}
	var rung *md.Rung
	for _, slot := range list.GroupDefaults {
		if slot.Group == md.Leads {
			for i := range slot.Rungs {
				if slot.Rungs[i].ModelID == model {
					rung = &slot.Rungs[i]
				}
			}
		}
	}
	if rung == nil {
		t.Fatal("missing synthetic lead model")
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{
		List:  list,
		Store: f.db, RequireRunnerPolicy: true,
		Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
			return modelpolicy.Inventory{Revision: placement.InventoryRevision, Placements: []md.Placement{placement}}, nil
		},
	}))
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
	if !managed {
		f.checkChatMissingAuthority(t, id, chat.start)
	}
	// A refusal must leave the same conversation recoverable when the original
	// choice becomes available again. No prompt, start or replacement session.
	prior := f.record(t, id)
	refused := func(reason string) {
		t.Helper()
		if _, err := f.resume(t, id, "Refuse this turn."); !errors.Is(err, errResumeSessionChanged) {
			t.Fatalf("%s got %v", reason, err)
		}
		if len(f.resumeStarts(t, f.connected)) != 1 || !proto.Equal(prior, f.record(t, id)) ||
			!storetest.Scalar[bool](t, f.observer, "SELECT session_id='scripted-session' AND state='stopped' AND start_id=$2 FROM agents WHERE id=$1", id, chat.start) {
			t.Fatalf("%s changed the stopped conversation", reason)
		}
	}
	if managed {
		rung.ModelID, rung.Canonical = alternate, alternate
		refused("different model")
		rung.ModelID, rung.Canonical = model, model
	}
	rung.Effort = "high"
	refused("different effort")
	rung.Effort = "medium"
	account := placement.SignInID
	placement.SignInID = recordsID(t)
	refused("different account")
	placement.SignInID = account
	placement.CredentialRevision = 1
	refused("older credential")
	placement.CredentialRevision = 3
	if !managed {
		// The local credential revision is a digest, not a renewal counter.
		refused("different local credential")
		placement.CredentialRevision = 2
	}
	placement.InventoryRevision = "refreshed"
	if _, err := f.resume(t, id, "Continue."); err != nil {
		t.Fatal(err)
	}
	resumed := f.lastStart(t)
	if p := resumed.GetLaunchPolicy().GetPlacement(); p.GetSignInId() != account || p.GetCredentialRevision() != placement.CredentialRevision || p.GetInventoryRevision() != placement.InventoryRevision ||
		resumed.GetSignInId() != initial.GetSignInId() || resumed.GetEffortId() != initial.GetEffortId() || resumed.ChatId != initial.ChatId {
		t.Fatal("reopened with the wrong account, credential revision, effort or chat")
	}
	if resumed.GetResumeSessionId() != "scripted-session" || resumed.GetModelId() != model || resumed.LaunchPolicy == nil || resumed.LaunchPolicy.ResolutionId == r.Id {
		t.Fatal("the chat needs both its saved session and new launch authority")
	}

	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		request, err := f.service.modelPolicy.OriginalRequest(ctx, tx, resumed.LaunchPolicy.ResolutionId)
		if err == nil && request.Request.TargetSignIn != account {
			t.Errorf("the new resolution did not pin the saved account")
		}
		return err
	})

	if managed {
		// A quota report can race a change of defaults. The failed start
		// must release its slot even if the retry would change the model.
		startID := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", id)
		rung.ModelID, rung.Canonical = alternate, alternate
		failure := &linkv1.AgentStartFailed{AgentId: id, StartId: startID, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED}
		if err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, f.connected, failure)
		}); err != nil {
			t.Fatalf("recording the refused chat start: %v", err)
		}
		if len(f.resumeStarts(t, f.connected)) != 2 || !storetest.Scalar[bool](t, f.observer, "SELECT session_id='scripted-session' AND state='failed' AND NOT holds_folder AND failure_reason='quota_exhausted' FROM agents WHERE id=$1", id) {
			t.Fatal("a refused retry must release the chat and keep the saved session")
		}
		if !storetest.Scalar[bool](t, f.observer, `SELECT a.state='refused' AND b.state='ended' FROM model_policy_attempts a
            JOIN model_policy_attempts b ON b.resolution_id=a.retry_resolution_id WHERE a.resolution_id=$1`, resumed.LaunchPolicy.ResolutionId) {
			t.Fatal("the incompatible retry was left pending")
		}
		rung.ModelID, rung.Canonical = model, model
		// An older start still has a valid selection for this same agent.
		f.checkChatMissingAuthority(t, id, startID)
		if _, err = f.resume(t, id, "Try again."); err != nil {
			t.Fatal(err)
		}
		if retry := f.lastStart(t); retry.GetResumeSessionId() != "scripted-session" || retry.GetSignInId() != account || retry.GetModelId() != model || retry.Goal != "Continue.\n\nTry again." {
			t.Fatal("the original chat must remain resumable after a refused retry")
		}
	}
}

// Simulate incomplete records inside a transaction. Each refusal rolls back
// the damage so the next attempt can prove the intact chat still resumes.
func (f *workersFixture) checkChatMissingAuthority(t *testing.T, id, start string) {
	t.Helper()
	for _, tc := range []struct{ name, query string }{
		{"missing selection", "DELETE FROM model_policy_agent_selections WHERE agent_id=$1 AND start_id=$2"},
		{"missing assignment", "DELETE FROM model_policy_assignments WHERE agent_id=$1 AND start_id=$2"},
		{"empty selection", "UPDATE model_policy_agent_selections SET selection='' WHERE agent_id=$1 AND start_id=$2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			starts := len(f.resumeStarts(t, f.connected))
			err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
				tag, err := tx.Exec(ctx, tc.query, id, start)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return store.NewDomainError("The fixture row was missing.")
				}
				_, err = f.service.resumeLocked(ctx, tx, f.connected, id, resumeRequest{automatic: true, withoutTurn: true})
				if !errors.Is(err, errResumeSessionChanged) || !automaticResumeRefused(err) {
					return store.NewDomainError("The automatic restart did not safely refuse the missing chat identity.")
				}
				_, err = f.service.resumeAgent(ctx, tx, id, "Continue.")
				if err == nil {
					return store.NewDomainError("The chat resumed without authority for this start.")
				}
				return err
			})
			if !errors.Is(err, errResumeSessionChanged) || len(f.resumeStarts(t, f.connected)) != starts {
				t.Fatalf("chat must refuse without issuing a new command, got %v", err)
			}
		})
	}
}
