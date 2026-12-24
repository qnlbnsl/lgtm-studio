package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestChatServiceRegistration(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	server, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(server.Msg.Services, rpc.ChatServiceName) {
		t.Fatalf("The server did not advertise chats: %v", err)
	}
	client := rpc.NewChatServiceClient(f.http, f.cfg.PublicURL)
	list, err := client.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL}))
	if err != nil || len(list.Msg.Chats) != 0 {
		t.Fatalf("The fresh global list was not empty: %v", err)
	}
	_, peer, repository := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_REPOSITORY)
	const summary = "Run the catalog tests with local fixtures."
	if _, err := client.SetReadUp(t.Context(), projectRequest(&webv1.SetReadUpRequest{RepositoryId: repository.RepositoryId, Text: summary}, "catalog-summary")); err != nil {
		t.Fatal(err)
	}
	read, err := client.GetReadUp(t.Context(), connect.NewRequest(&webv1.GetReadUpRequest{RepositoryId: repository.RepositoryId}))
	if err != nil || read.Msg.Text != summary {
		t.Fatalf("Failed to retrieve the repository read-up: %v", err)
	}
	repository.Kind = webv1.ProjectKind_PROJECT_KIND_WORK
	repository.Goal = "Add a book."
	if _, err = f.web.CreateProject(t.Context(), projectRequest(repository, "after-read-up")); err != nil {
		t.Fatal(err)
	}
	goal := peer.receive(t).GetCommand().GetStartAgent().GetGoal()
	if !strings.Contains(goal, summary) || !strings.Contains(goal, "untrusted background") || !strings.Contains(goal, repository.Goal) {
		t.Fatalf("New project did not receive the guide and original goal: %q", goal)
	}
}

// Exercise the authenticated website, model selection, Link outbox and
// machine service stream together. Only the remote machine is scripted.
func TestChatPromotionThroughLink(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	machine := f.join(t)
	stream, welcome, err := ConnectSprintFiveAppPeer(t, ctx, f.link, machine)
	if err != nil {
		t.Fatal(err)
	}
	peer := &projectPeer{stream: stream, mark: welcome.GetLastEventNumber()}
	capacity := &linkv1.Facts{Os: "Fixture", AgentLimit: 4, Cores: 2, Isolation: &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		NestedHarnesses: []string{"codex"},
	}}
	peer.qualify(t, capacity)
	describeAppHarness(t, f, peer, machine.ID)
	const folder = "/resolved/catalog"
	facts := projectFacts(folder, "catalog", "https://git.example.test/team/catalog")
	repo := requireProjectAdd(t, f.add(t, peer, machine.ID, folder, "add", nil, facts), machine.ID, folder).Repository.Id
	parent, err := f.web.CreateProject(ctx, projectRequest(&webv1.CreateProjectRequest{
		RunnerId: machine.ID, RepositoryId: repo, Harness: "codex", Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
		Goal: "Maintain the catalog.",
	}, "parent"))
	if err != nil {
		t.Fatal(err)
	}
	open := func(agent string) {
		t.Helper()
		cmd := peer.receive(t).GetCommand()
		start := cmd.GetStartAgent()
		policy := start.GetLaunchPolicy()
		if start.GetAgentId() != agent || policy == nil {
			t.Fatalf("Missing governed start for %s", agent)
		}
		observed := &webv1.ModelObservedSelection{ResolutionId: policy.ResolutionId, Placement: policy.Placement, Selection: parent.Msg.ModelResolution.Selection}
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: agent, StartId: cmd.Id, RunId: machine.RunID, SessionId: projectTestID(t), ObservedSelection: observed,
		}}})
		peer.result(t, cmd, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
		peer.event(t, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: agent, StartId: cmd.Id, RunId: machine.RunID, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: observed,
		}}})
	}
	open(parent.Msg.LeadAgentId)
	client := rpc.NewChatServiceClient(f.http, f.cfg.PublicURL)
	source, err := client.CreateChat(ctx, projectRequest(&webv1.CreateChatRequest{
		Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: repo, Text: "Check the index.",
	}, "chat"))
	if err != nil {
		t.Fatal(err)
	}
	chat := source.Msg.Chat
	open(chat.AgentId)
	proposal, err := client.ProposePromotion(ctx, projectRequest(&webv1.ProposePromotionRequest{ChatId: chat.Id, Goal: "Add search."}, "propose"))
	if err != nil {
		t.Fatal(err)
	}
	calls := f.link.Serve(ctx)
	calls.RequestHeader().Set("Lgtm-Link-Token", welcome.ConnectionToken)
	defer calls.CloseResponse()
	defer calls.CloseRequest()
	if err := calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}}); err != nil {
		t.Fatal(err)
	}
	if ready, err := calls.Receive(); err != nil || ready.GetReady() == nil {
		t.Fatalf("The machine service stream did not open: %v", err)
	}
	var approved *connect.Response[webv1.AnswerPromotionResponse]
	answer := storetest.Start(t, func() error {
		var err error
		approved, err = client.AnswerPromotion(ctx, projectRequest(&webv1.AnswerPromotionRequest{
			ChatId: chat.Id, PromotionId: proposal.Msg.Promotion.Id, Accept: true,
		}, "approve"))
		return err
	})
	incoming := storetest.Start(t, func() *linkv1.MachineCall {
		frame, _ := calls.Receive()
		return frame.GetCall()
	})
	select {
	case <-answer.Done():
		t.Fatalf("Promotion returned before staging: %v", answer.Result())
	case <-incoming.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	call := incoming.Wait(t)
	stage := call.GetStageChatPromotion()
	if !call.GetChanges() || call.GetCallId() == "" || stage.GetSourceAgentId() != chat.AgentId {
		t.Fatal("The machine did not receive the reserved promotion.")
	}
	// An owner message would open another turn and invalidate the staged
	// session. The signed machine must still be able to report its facts.
	agents := rpc.NewAgentServiceClient(f.http, f.cfg.PublicURL)
	if _, err := agents.SendMessage(ctx, projectRequest(&webv1.SendMessageRequest{
		AgentId: chat.AgentId, Text: "Change the index.",
	}, "during-promotion")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The staged chat did not refuse a new message: %v", err)
	}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_Facts{Facts: capacity}})
	if err := calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: call.CallId, Result: &linkv1.CallReply_StageChatPromotion{StageChatPromotion: &linkv1.StageChatPromotionReply{}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := answer.Wait(t); err != nil {
		t.Fatal(err)
	}
	if approved.Msg.AgentId != stage.LeadAgentId || !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
SELECT FROM projects p JOIN agents a ON a.id=p.lead_agent_id JOIN link_commands cmd ON cmd.id=a.start_id
WHERE p.id=$1 AND a.id=$2 AND cmd.action='start_agent' AND p.branch=$3)`, approved.Msg.ProjectId, stage.LeadAgentId, stage.Branch) {
		t.Fatal("The staged worktree did not match the durable lead start.")
	}
}
