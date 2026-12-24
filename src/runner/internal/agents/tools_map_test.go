package agents

import (
	"context"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestMapToolsAreListedOnlyForStartsThatHaveThem checks that a lead, an import lead and a worker
// list map_find, map_show and map_path only when the server started them with map_tools, that no
// other set lists them, and that no start but the dedicated agent lists an architecture_ tool.
func TestMapToolsAreListedOnlyForStartsThatHaveThem(t *testing.T) {
	t.Parallel()
	lead := linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	worker := linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	starts := map[string]struct {
		start *linkv1.StartAgent
		want  bool
	}{
		"a lead with the map":                {&linkv1.StartAgent{ToolSet: lead, MapTools: true}, true},
		"an import lead with the map":        {&linkv1.StartAgent{ToolSet: lead, ImportLead: true, MapTools: true}, true},
		"a builder with the map":             {&linkv1.StartAgent{ToolSet: worker, MapTools: true}, true},
		"a lead without the map":             {&linkv1.StartAgent{ToolSet: lead}, false},
		"a reviewer or a test writer":        {&linkv1.StartAgent{ToolSet: worker}, false},
		"the repository agent":               {&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, MapTools: true}, false},
		"a repository chat":                  {&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, ChatId: "chat-1", MapTools: true}, false},
		"a project chat":                     {&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT, ChatId: "chat-2", MapTools: true}, false},
		"a lead's chat":                      {&linkv1.StartAgent{ToolSet: lead, ChatId: "chat-3", MapTools: true}, false},
		"a global chat":                      {&linkv1.StartAgent{ToolSet: lead, GlobalChat: true, MapTools: true}, false},
		"the dedicated Architecture agent":   {&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE, MapTools: true}, false},
		"a start without tools and with map": {&linkv1.StartAgent{MapTools: true}, false},
	}
	for name, test := range starts {
		scope := startToolScope(test.start)
		names := scope.names()
		var defined []string
		for _, definition := range scope.definitions() {
			defined = append(defined, definition["name"].(string))
		}
		for _, tool := range mapToolNames {
			if slices.Contains(names, tool) != test.want || slices.Contains(defined, tool) != test.want {
				t.Errorf("%s lists %s: %t, defines it: %t, want %t", name, tool, slices.Contains(names, tool), slices.Contains(defined, tool), test.want)
			}
		}
		if test.start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
			for _, tool := range names {
				if strings.HasPrefix(tool, "architecture_") {
					t.Errorf("%s lists %s", name, tool)
				}
			}
		}
		if test.want && test.start.GetImportLead() && !slices.Contains(names, "record_design") {
			t.Errorf("%s lost record_design", name)
		}
	}
	// The map tools take the arguments of the lookups of the same kind, with their own description.
	scope := startToolScope(withTools(&linkv1.StartAgent{ToolSet: worker, MapTools: true}))
	for _, definition := range scope.definitions() {
		name, _ := definition["name"].(string)
		if !slices.Contains(mapToolNames, name) {
			continue
		}
		description, _ := definition["description"].(string)
		schema, _ := definition["inputSchema"].(map[string]any)
		if !strings.Contains(description, "saved Architecture map") || schema["additionalProperties"] != false {
			t.Errorf("%s has the description %q and the schema %v", name, description, schema)
		}
	}
}

// TestMapToolsSendOnlyTheirLookups checks the requests of the map tools: each is the lookup of its
// kind, and none reads source, overviews, files or writes.
func TestMapToolsSendOnlyTheirLookups(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		tool, arguments string
		kind            linkv1.ArchitectureLookupKind
		check           func(*linkv1.ArchitectureLookup) bool
	}{
		{mapFindTool, `{"query":"checkout"}`, linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND,
			func(l *linkv1.ArchitectureLookup) bool { return l.GetQuery() == "checkout" }},
		{mapShowTool, `{"item":"web/app.ts","page":1}`, linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW,
			func(l *linkv1.ArchitectureLookup) bool { return l.GetItem() == "web/app.ts" && l.GetPage() == 1 }},
		{mapPathTool, `{"from":"web/app.ts","to":"server/main.go"}`, linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH,
			func(l *linkv1.ArchitectureLookup) bool {
				return l.GetItem() == "web/app.ts" && l.GetTo() == "server/main.go"
			}},
	} {
		request, refusal := toolRequest(test.tool, []byte(test.arguments))
		if refusal != "" {
			t.Fatalf("%s was refused: %s", test.tool, refusal)
		}
		lookup := request.GetArchitecture().GetLookup()
		if lookup.GetKind() != test.kind || !test.check(lookup) || !mapToolLookup(request.GetArchitecture()) {
			t.Errorf("%s sent %v", test.tool, request)
		}
	}
	if _, refusal := toolRequest(mapFindTool, []byte(`{"query":"x","path":"secrets.env"}`)); refusal == "" {
		t.Errorf("map_find accepted an argument that it does not declare")
	}
	if _, refusal := toolRequest(mapShowTool, []byte(`{}`)); refusal == "" {
		t.Errorf("map_show accepted a call without an item")
	}
	for _, kind := range []linkv1.ArchitectureLookupKind{linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW,
		linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES} {
		if mapToolLookup(&linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{Kind: kind}}}) {
			t.Errorf("the lookup %s counts as a map lookup", kind)
		}
	}
}

// TestMapToolsRelayOnlyLookupsOverTheSocket checks the relay of the runner: a builder with the map
// tools reaches the link with a lookup and with nothing else of the Architecture tool, and a
// builder without them reaches nothing.
func TestMapToolsRelayOnlyLookupsOverTheSocket(t *testing.T) {
	t.Parallel()
	const agent, start, run = "agent-builder", "start-builder", "run-builder"
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{Text: "From the saved map drawn at commit 1234567890ab."}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: run, Limit: 1, Tools: caller,
		toolsSocket: shortRunnerSocket(t),
		Emit:        func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		r.workers.Wait()
	})
	builder := func(agent, start string, mapTools bool) *mcpHarness {
		l := newLead(agent, start, run)
		l.toolScope = startToolScope(withTools(&linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, MapTools: mapTools}))
		r.mu.Lock()
		r.leads[start] = l
		r.mu.Unlock()
		server, err := r.grantTools(l)
		if err != nil {
			t.Fatal(err)
		}
		return startFixtureTool(t, server)
	}
	with := builder(agent, start, true)
	names, failure, text := listAndCall(t, with, mapFindTool, map[string]any{"query": "checkout"})
	if failure != "" || !strings.Contains(text, "saved map") || !slices.Contains(names, mapPathTool) {
		t.Fatalf("a builder's map_find returned %q with the list %q and error %q", text, names, failure)
	}
	// The tools of the dedicated agent stay refused, also when the model calls them by name.
	for tool, arguments := range map[string]map[string]any{
		architectureOverviewTool:   {},
		architectureFilesTool:      {},
		architectureReadSourceTool: {"path": "web/app.ts"},
		architectureAnswerTool:     {"text": "An answer."},
	} {
		if text, isError := with.call(tool, arguments); !isError {
			t.Errorf("a builder with the map tools called %s: %q", tool, text)
		}
	}
	without := builder("agent-reviewer", "start-reviewer", false)
	names, failure, _ = listAndCall(t, without, "", nil)
	if failure != "" || slices.Contains(names, mapFindTool) {
		t.Fatalf("a reviewer lists %q with error %q", names, failure)
	}
	if text, isError := without.call(mapFindTool, map[string]any{"query": "checkout"}); !isError {
		t.Errorf("a reviewer called map_find: %q", text)
	}
	calls := caller.recorded()
	if len(calls) != 1 || calls[0].GetAgentId() != agent || calls[0].GetStartId() != start ||
		calls[0].GetArchitecture().GetLookup().GetKind() != linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND {
		t.Fatalf("the link received %v", calls)
	}
}
