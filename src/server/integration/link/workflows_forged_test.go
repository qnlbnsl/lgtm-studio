package linktest

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// forge sends a call of an agent to the server past the runner, with the runner's own token, and
// returns the server's refusal. The runner would not offer the tool to the agent.
func (f *workflowsFixture) forge(t *testing.T, agentID string, request *linkv1.CallToolRequest) *linkv1.ToolRefusal {
	t.Helper()
	calls := f.relay.sideCalls()
	if len(calls) == 0 {
		t.Fatal("The runner made no call whose token a forged call can use.")
	}
	request.AgentId, request.CallId = agentID, newPairedID()
	request.StartId = scalar[string](t, f.db, "SELECT start_id FROM agents WHERE id = $1", agentID)
	request.RunId = scalar[string](t, f.db, "SELECT run_id FROM agents WHERE id = $1", agentID)
	call := connect.NewRequest(request)
	call.Header().Set(sprintSevenTokenHeader, calls[len(calls)-1].token)
	reply, err := f.server.Link().CallTool(t.Context(), call)
	if err != nil {
		t.Fatalf("The forged call failed before the server answered it: %v", err)
	}
	if reply.Msg.GetRefusal() == nil {
		t.Fatalf("The forged call was answered with %v.", reply.Msg)
	}
	return reply.Msg.GetRefusal()
}

// The server decides each call by the tool and by its permission, whatever the runner offered. For
// the architecture map the tool is the exact action of the request.
func TestWorkflowRefusesForgedCalls(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, &webv1.AgentProfile{Id: "permissions", Name: "Permissions", Prompt: "Work.", Tools: []string{"return_result", "stop_worker"},
		Permissions: []string{"repository.read", "repository.write", "result.return", "agents.start", "map.read", "map.plan", "browser.use", "tests.run"}})
	f.saveProfile(t, 0, &webv1.AgentProfile{Id: "tools", Name: "Tools", Prompt: "Work.",
		Tools:       []string{"return_result", "map_find", "architecture_find", "architecture_describe", "browser_tab", "run_tests"},
		Permissions: []string{"repository.read", "repository.write", "result.return"}})
	ids := map[string]string{}
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		return config
	}
	for _, profile := range []string{"permissions", "tools"} {
		f.saveWorkflow(t, 0, &webv1.Workflow{Id: profile, Name: profile, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
			ownPlace("main", profile, nil),
		}})
		ids[profile] = f.create(t, profile, "Forged calls of "+profile, true).GetLeadAgentId()
		f.log.wait(t, sprintSixWait, "the agent to work", ids[profile], func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_WORKING })
	}
	lookup := func(kind linkv1.ArchitectureLookupKind) *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Architecture{Architecture: &linkv1.ArchitectureToolRequest{
			Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{Kind: kind, Query: "server"}}}}}
	}
	find := linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND
	describe := func() *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Architecture{Architecture: &linkv1.ArchitectureToolRequest{
			Action: &linkv1.ArchitectureToolRequest_Describe{Describe: &linkv1.ArchitectureDescriptionBatch{}}}}}
	}
	browser := func() *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_BrowserTab{BrowserTab: &webv1.BrowserCommand{}}}
	}
	tests := func() *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RunTests{RunTests: &linkv1.RunTestsRequest{}}}
	}
	stop := func(agent string) *linkv1.CallToolRequest {
		return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StopWorker{StopWorker: &linkv1.StopWorkerRequest{WorkerId: agent}}}
	}
	const noTool, noPermission, unknown = " does not have the tool ", " lacks its permission ", "names no tool that Studio knows"
	for name, tc := range map[string]struct {
		agent, want string
		request     *linkv1.CallToolRequest
	}{
		"map lookup without the tool":            {"permissions", noTool + "architecture_find", lookup(find)},
		"map lookup without the permission":      {"tools", noPermission, lookup(find)},
		"another lookup than the tool":           {"tools", noTool + "architecture_overview", lookup(linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW)},
		"map plan without the tool":              {"permissions", noTool + "architecture_describe", describe()},
		"map plan without the permission":        {"tools", noPermission, describe()},
		"a lookup of no kind":                    {"permissions", unknown, lookup(0)},
		"an architecture request without action": {"permissions", unknown, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Architecture{Architecture: &linkv1.ArchitectureToolRequest{}}}},
		"the browser tab without the tool":       {"permissions", noTool + "browser_tab", browser()},
		"the browser tab without the permission": {"tools", noPermission, browser()},
		"tests without the tool":                 {"permissions", noTool + "run_tests", tests()},
		"tests without the permission":           {"tools", noPermission, tests()},
		"an agent of another project":            {"permissions", "The workflow does not let the agent main stop", stop(ids["tools"])},
	} {
		refusal := f.forge(t, ids[tc.agent], tc.request)
		if refusal.GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED || !strings.Contains(refusal.GetSentence(), tc.want) {
			t.Errorf("%s was refused as %s with %q, want %q.", name, refusal.GetKind(), refusal.GetSentence(), tc.want)
		}
	}
	pages := lgtmv1connect.NewBrowserServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	for _, id := range ids {
		if _, err := pages.ListenBrowser(t.Context(), partThreeBKeyed(&webv1.ListenBrowserRequest{AgentId: id})); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("A page that offers its browser to the agent was answered with %v.", err)
		}
	}

	// An agent that has no assignment has no authority and gives none over itself.
	execute(t, f.db, "DELETE FROM workflow_assignments WHERE agent_id = '"+ids["tools"]+"'")
	if refusal := f.forge(t, ids["permissions"], stop(ids["tools"])); refusal.GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
		t.Errorf("The stop of an agent without an assignment was refused as %s with %q.", refusal.GetKind(), refusal.GetSentence())
	}
	if refusal := f.forge(t, ids["tools"], tests()); refusal.GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
		t.Errorf("The call of an agent without an assignment was refused as %s with %q.", refusal.GetKind(), refusal.GetSentence())
	}
}
