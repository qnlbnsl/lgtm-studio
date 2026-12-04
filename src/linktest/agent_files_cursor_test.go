package linktest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The Cursor half of check H13 of stage 2, part 10 (docs/specs/2026-12-02-guardrail-files-design.md),
// item P4 of docs/specs/2026-12-04-final-gaps-design.md. A Cursor document of the global level
// reaches a real Cursor start through the recorded Cursor stand-in, merged under LGTM Studio's keys,
// and the start's Setup shows those keys read-only. The Gemini half moved to the Antigravity build.
//
// The check builds the real client and the stand-in and starts a Cursor lead, so it takes longer
// than 20 seconds on a loaded host.
func TestAgentFilesCursorDocumentReachesTheAgent(t *testing.T) {
	const rule = "H13 Cursor global rule."
	const document = `{
  "network": {"useHttp1ForAgent": true},
  "mcpServers": {"owner-docs": {"command": "owner-docs-server", "args": ["--stdio"]}}
}`
	cf := newCursorFixture(t, nil)
	cf.addKey(t)
	f := &filesFixture{signInFixture: cf.signInFixture,
		files: lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(cf.server.HTTPClient), cf.server.URL)}

	err := f.saveDocument(t, globalLevel, "cursor", `{"approvalMode": "unrestricted"}`, levelGlobal)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "approvalMode") {
		t.Fatalf("A Cursor document with a reserved key was not refused by name (%v).", err)
	}
	f.saveText(t, globalLevel, rule, levelGlobal)
	f.requireDocument(t, globalLevel, "cursor", document, levelGlobal)

	project := cf.createProject(t, "Cursor agent files goal", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
	lead := project.GetLeadAgentId()
	var startID string
	waitFor(t, filesWait, "the Cursor lead's start", func() bool {
		cf.machine.mu.Lock()
		defer cf.machine.mu.Unlock()
		for _, id := range cf.machine.starts {
			if cf.machine.commands[id].GetAgentId() == lead {
				startID = id
			}
		}
		return startID != ""
	})
	var report filesReport
	waitFor(t, filesWait, "the Cursor stand-in's report of its folder", func() bool {
		body, err := os.ReadFile(cf.machine.marker(startID, "files.json"))
		return err == nil && json.Unmarshal(body, &report) == nil
	})

	config := report.file("cli-config.json")
	if config == nil {
		t.Fatalf("The Cursor folder holds no cli-config.json: %v.", report.under(""))
	}
	var settings struct {
		Network      map[string]any `json:"network"`
		ApprovalMode string         `json:"approvalMode"`
		Version      int            `json:"version"`
		Attribution  map[string]any `json:"attribution"`
		Permissions  struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(config.Text), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Network["useHttp1ForAgent"] != true {
		t.Errorf("The owner's key of the global Cursor document did not reach cli-config.json: %s.", config.Text)
	}
	if settings.ApprovalMode != "auto-review" || settings.Version != 1 || len(settings.Attribution) != 2 {
		t.Errorf("LGTM Studio's keys do not win in cli-config.json: %s.", config.Text)
	}
	mcp := report.file("mcp.json")
	if mcp == nil {
		t.Fatal("The Cursor folder holds no mcp.json.")
	}
	var servers struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(mcp.Text), &servers); err != nil {
		t.Fatal(err)
	}
	var own string
	for name := range servers.MCPServers {
		if strings.HasPrefix(name, "lgtm-") {
			own = name
		}
	}
	if servers.MCPServers["owner-docs"] == nil || own == "" || len(servers.MCPServers) != 2 {
		t.Errorf("mcp.json does not hold the owner's tool server beside LGTM Studio's: %s.", mcp.Text)
	}
	if !strings.Contains(strings.Join(settings.Permissions.Allow, " "), "Mcp("+own+":*)") {
		t.Errorf("cli-config.json does not allow LGTM Studio's tool server %s: %v.", own, settings.Permissions.Allow)
	}

	setup := f.waitSetup(t, lead, startID)
	if composed, ok := setupFile(setup, "cli-config.json"); !ok || !strings.Contains(composed, "useHttp1ForAgent") {
		t.Errorf("Setup does not show the composed cli-config.json: %q.", composed)
	}
	var fixed string
	for _, file := range setup.GetFixed() {
		if file.GetPath() == "cli-config.json" {
			fixed = file.GetText()
		}
	}
	for _, key := range []string{"approvalMode", "attribution", "permissions", "version", "lgtm-"} {
		if !strings.Contains(fixed, key) {
			t.Errorf("Setup's LGTM Studio keys of Cursor lack %s: %q.", key, fixed)
		}
	}
	if !strings.Contains(setup.GetInstructions(), rule) {
		t.Error("The Cursor start's instructions do not hold the global guardrail text.")
	}
}
