package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCursorStartKeepsNativeURLServers(t *testing.T) {
	t.Parallel()
	const config = `{"mcpServers":{"docs":{"url":"https://docs.example/mcp","headers":{"Authorization":"${env:LGTM_SECRET_DOCS}"}}}}`
	files := []*linkv1.AgentFile{
		{Path: cursorConfigName, Content: []byte("{}")},
		{Path: cursorMCPName, Content: []byte(config)},
	}
	r, _ := newSignInRunner(t, &signInFetcherDouble{})
	r.opts.StartFiles = &startFilesDouble{pages: onePage(files...), secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_DOCS", Value: "fixture-token"}}}
	req := filesStart(cursorHarness, files)
	l := &lead{agent: signInTestAgent, id: signInTestStart}
	if reason := r.prepareSignIn(t.Context(), l, req); reason != startPrepared {
		t.Fatal(reason)
	}
	launch, err := r.resolveLaunch(t.Context(), l, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareCursorLaunch(launch, req.PermissionLevel); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(launch.SignIn.Home, ".cursor", cursorMCPName))
	if err != nil || len(launch.SignIn.Servers) != 0 || len(launch.SignIn.Secrets) != 1 {
		t.Fatalf("invalid Cursor server delivery (%v)", err)
	}
	var doc struct {
		MCPServers map[string]struct {
			URL     string
			Headers map[string]string
		}
	}
	if json.Unmarshal(got, &doc) != nil || doc.MCPServers["docs"].URL != "https://docs.example/mcp" ||
		doc.MCPServers["docs"].Headers["Authorization"] != "${env:LGTM_SECRET_DOCS}" {
		t.Fatal("the Cursor profile did not preserve the URL and environment reference")
	}
}

// The composed Cursor files of a start keep the owner's keys and tool servers, and LGTM Studio's
// keys and tool server win over them (stage 2, part 10, rules 15 and 18).
func TestCursorLaunchMergesTheComposedAgentFiles(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	files := []*linkv1.AgentFile{
		{Path: cursorConfigName, Content: []byte(`{"hooksEnabled":true,"network":{"useHttp1ForAgent":true}}`)},
		{Path: cursorMCPName, Content: []byte(`{"mcpServers":{"owner-docs":{"command":"docs","env":{"TOKEN":"${env:LGTM_SECRET_DOCS}"}},"LGTM-planted":{"command":"x"}}}`)},
	}
	if err := writeAgentFiles(home, cursorHarness, files); err != nil {
		t.Fatal(err)
	}
	launch := adapterLaunch{Harness: cursorHarness, SignIn: &harnessSignIn{Home: home},
		Tools: &acpToolServer{Command: "/tool", Args: []string{"mcp", "/socket"}, Ticket: "fixture-tool-ticket"}}
	if err := prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW); err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	readJSON(t, filepath.Join(home, cursorConfigName), &config)
	network, _ := config["network"].(map[string]any)
	if config["hooksEnabled"] != true || network["useHttp1ForAgent"] != true {
		t.Fatalf("The owner's keys are gone from cli-config.json: %v.", config)
	}
	if config["approvalMode"] != "auto-review" || config["version"] != float64(1) || config["attribution"] == nil || config["editor"] == nil {
		t.Fatalf("LGTM Studio's keys are not in cli-config.json: %v.", config)
	}
	var mcp struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	readJSON(t, filepath.Join(home, cursorMCPName), &mcp)
	alias, err := os.ReadFile(filepath.Join(home, cursorServerNameFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(mcp.MCPServers) != 2 || mcp.MCPServers["owner-docs"] == nil || mcp.MCPServers[string(alias)] == nil {
		t.Fatalf("mcp.json does not hold the owner's server beside LGTM Studio's alone: %v.", mcp.MCPServers)
	}
	var fixed struct {
		Attribution map[string]bool
		Permissions struct{ Allow []string }
	}
	readJSON(t, filepath.Join(home, cursorConfigName), &fixed)
	if len(fixed.Attribution) != 2 || fixed.Attribution["attributeCommitsToAgent"] || fixed.Attribution["attributePRsToAgent"] ||
		!slices.Contains(fixed.Permissions.Allow, "Mcp("+string(alias)+":*)") {
		t.Fatal("The composed Cursor launch lost LGTM Studio's attribution settings or its tool server's allow rule.")
	}

	// A start without tools keeps the owner's server where the pinned loader reads it.
	launch.Tools = nil
	if err := prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); err != nil {
		t.Fatal(err)
	}
	mcp.MCPServers = nil
	readJSON(t, filepath.Join(home, ".cursor", cursorMCPName), &mcp)
	if len(mcp.MCPServers) != 1 || mcp.MCPServers["owner-docs"] == nil {
		t.Fatalf("The loader's mcp.json without tools = %v.", mcp.MCPServers)
	}

	// A start without agent files gets LGTM Studio's keys alone.
	if err := writeAgentFiles(home, cursorHarness, nil); err != nil {
		t.Fatal(err)
	}
	if err := prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); err != nil {
		t.Fatal(err)
	}
	config = nil
	readJSON(t, filepath.Join(home, cursorConfigName), &config)
	if _, ok := config["hooksEnabled"]; ok || config["approvalMode"] != "unrestricted" {
		t.Fatalf("A start without agent files kept an earlier start's keys: %v.", config)
	}
	if _, err := os.Lstat(filepath.Join(home, cursorMCPName)); !os.IsNotExist(err) {
		t.Fatalf("A start without servers kept mcp.json (%v).", err)
	}

	// A composed file that is not a JSON object fails the start.
	if err := os.WriteFile(filepath.Join(home, cursorConfigName), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); err == nil {
		t.Fatal("A composed cli-config.json that is not an object was accepted.")
	}
}

func readJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, value); err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
}
