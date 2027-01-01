package agents

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestRecordingToolsUseTypedRequestsAndResults(t *testing.T) {
	t.Parallel()
	const commit = "1234567890abcdef1234567890abcdef12345678"
	newServer := func(t *testing.T) *mcpToolServer {
		return &mcpToolServer{
			relay: func(_ context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
				if mocks := request.GetRecordMocks(); mocks != nil {
					if len(mocks.GetScreens()) == 0 {
						if mocks.Commit != commit || len(mocks.Components) != 1 || mocks.Components[0].SourcePath != "kit/button.tsx" ||
							mocks.Components[0].DemoPath != "demo.html" || len(mocks.Components[0].ScreenIds) != 0 {
							t.Fatalf("library arguments became %v", mocks)
						}
						return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: &linkv1.RecordMocksResult{Revision: 1}}}, nil
					}
					screen := mocks.GetScreens()[0]
					if mocks.GetCommit() != commit || screen.GetKind() != linkv1.ScreenKind_SCREEN_KIND_PHONE ||
						screen.GetStates()[0].GetPath() != "loading.html" || mocks.GetFields()[0].GetMatch() != linkv1.FieldMatch_FIELD_MATCH_DIFFERS {
						t.Fatalf("mockup arguments became %v", mocks)
					}
					return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: &linkv1.RecordMocksResult{
						Revision: 2, ChangedScreens: []string{"home"}}}}, nil
				}
				if design := request.GetRecordDesign(); design != nil {
					if design.GetCommit() != commit || design.GetFile() != "design.pen" ||
						design.GetComponents()[0].GetRows()[0] != "Primary" || design.GetValues()[0].GetGroup() != linkv1.DesignGroup_DESIGN_GROUP_PALETTE {
						t.Fatalf("design arguments became %v", design)
					}
					return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RecordDesign{RecordDesign: &linkv1.RecordDesignResult{
						Revision: 3}}}, nil
				}
				t.Fatalf("unexpected request %v", request)
				return nil, nil
			},
		}
	}
	for _, test := range []struct{ name, arguments, want string }{
		{"record_mocks", `{"commit":"` + commit + `","screens":[{"id":"home","name":"Home","kind":"phone","path":"home.html",` +
			`"states":[{"name":"Loading","path":"loading.html"}]}],"fields":[{"entity":"Project","name":"Name","match":"differs","screen_ids":["home"]}]}`,
			`{"changed_screens":["home"],"revision":2}`},
		{"record_mocks", `{"commit":"` + commit + `","screens":[],"components":[{"id":"button","name":"Button","source_path":"kit/button.tsx","demo_path":"demo.html","screen_ids":[]}]}`,
			`{"changed_screens":[],"revision":1}`},
		{"record_design", `{"commit":"` + commit + `","file":"design.pen","components":[{"name":"Button","rows":["Primary"]}],` +
			`"values":[{"group":"palette","name":"Accent","design_value":"blue","website_value":"green"}]}`, `{"revision":3}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := newServer(t)
			result := server.call(t.Context(), json.RawMessage(`{"name":"`+test.name+`","arguments":`+test.arguments+`}`))
			content, _ := result["content"].([]map[string]string)
			if result["isError"] != false || len(content) != 1 || content[0]["text"] != test.want {
				t.Fatalf("received %v, want %s", result, test.want)
			}
			calls := codexCalls{open: map[string]string{"recording": test.name}}
			if !calls.approves(acpPermission{callID: "recording", mcpApproval: true}, repositoryToolNames) {
				t.Fatal("Codex refused the recording tool")
			}
		})
	}
}

func TestRecordingToolsAreListedForTheirAgentSets(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		set           linkv1.AgentToolSet
		mocks, design bool
	}{
		{linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED, false, false},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, true, false},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, false, false},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, true, true},
	} {
		var mocks, design bool
		for _, tool := range toolsOfSet(test.set) {
			mocks = mocks || tool["name"] == "record_mocks"
			design = design || tool["name"] == "record_design"
		}
		if mocks != test.mocks || design != test.design {
			t.Errorf("%s lists record_mocks=%t and record_design=%t", test.set, mocks, design)
		}
	}
}

func TestRecordingToolsRelayOverRunnerSocket(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]*linkv1.StartAgent{
		"repository": {ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY},
		"team":       {ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: true, TeamLead: true},
		"import":     {ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testRecordingRelay(t, startToolScope(withTools(start)), !start.TeamLead)
		})
	}
}

func testRecordingRelay(t *testing.T, scope toolScope, canAskOwner bool) {
	const agent, start, run = "agent-repository", "start-repository", "run-repository"
	const commit = "1234567890abcdef1234567890abcdef12345678"
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_RecordMocks{RecordMocks: &linkv1.RecordMocksResult{
			Revision: 2, ChangedScreens: []string{"home"}}}},
		{Result: &linkv1.CallToolResponse_RecordDesign{RecordDesign: &linkv1.RecordDesignResult{Revision: 3}}},
		{Result: &linkv1.CallToolResponse_StartImportPreview{StartImportPreview: &linkv1.StartImportPreviewResult{PreviewId: "managed", State: "running"}}},
		{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Fragment: "{}"}}},
		{Result: &linkv1.CallToolResponse_Openpencil{Openpencil: &linkv1.OpenPencilResult{ResultJson: `{"list_id":"pages","status":"queued"}`}}},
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
	l := newLead(agent, start, run)
	l.toolScope = scope
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}

	tool := startFixtureTool(t, server)
	_, failure, mocks := listAndCall(t, tool, "record_mocks", map[string]any{
		"commit": commit, "screens": []map[string]any{{"id": "home", "name": "Home", "kind": "desktop", "path": "home.html"}},
	})
	if failure != "" || mocks != `{"changed_screens":["home"],"revision":2}` {
		t.Fatalf("record_mocks returned %q with list error %q", mocks, failure)
	}
	_, failure, design := listAndCall(t, tool, "record_design", map[string]any{"commit": commit, "file": "design.pen", "source_paths": []string{"design/DESIGN.md", "design/builds"}})
	if failure != "" || design != `{"revision":3}` {
		t.Fatalf("record_design returned %q with list error %q", design, failure)
	}

	want := 2
	if scope.importLead {
		names, errText, _ := listAndCall(t, tool, "start_import_preview", map[string]any{"name": "sample", "component": "web", "command": "pnpm preview", "port": 4179, "retry_failed": true})
		if errText != "" || slices.Contains(names, "ask_owner") != canAskOwner || slices.Contains(names, "browser_tab") {
			t.Fatalf("unexpected role over socket %v %q", names, errText)
		}
		listAndCall(t, tool, "read_design_record", map[string]any{"kind": "preview", "preview_id": "managed", "route": "/", "style_properties": []string{"--accent"}, "style_attributes": map[string]string{"data-theme": "dark"}, "style_selector": ":root", "color_scheme": "dark"})
		_, errText, queued := listAndCall(t, tool, "capture_ui_page", map[string]any{"list_id": "pages", "preview_id": "managed", "states": []any{map[string]any{"key": "key", "script": map[string]any{"route": "/"}}}})
		if errText != "" || queued != `{"result":{"list_id":"pages","status":"queued"}}` {
			t.Fatal("capture list", errText, queued)
		}
		want = 5
	}
	calls := caller.recorded()
	if len(calls) != want {
		t.Fatalf("the link received %d calls, want %d", len(calls), want)
	}
	if scope.importLead && (!calls[2].GetStartImportPreview().GetRetryFailed() || calls[3].GetReadDesignRecord().GetStyleAttributes()["data-theme"] != "dark") {
		t.Fatal("managed preview options were lost on the socket")
	}
	for _, call := range calls {
		if call.GetAgentId() != agent || call.GetStartId() != start || call.GetRunId() != run || call.GetCallId() == "" {
			t.Fatalf("the link received an incorrect start or call identity: %v", call)
		}
	}
	if got := calls[0].GetRecordMocks(); got.GetCommit() != commit || len(got.GetScreens()) != 1 ||
		got.GetScreens()[0].GetPath() != "home.html" {
		t.Fatalf("record_mocks reached the link as %v", calls[0])
	}
	if got := calls[1].GetRecordDesign(); got.GetCommit() != commit || got.GetFile() != "design.pen" || len(got.SourcePaths) != 2 || got.SourcePaths[1] != "design/builds" {
		t.Fatalf("record_design reached the link as %v", calls[1])
	}
}
