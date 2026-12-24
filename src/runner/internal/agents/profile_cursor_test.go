package agents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCursorProfileWithRecordedChoices(t *testing.T) {
	t.Parallel()
	fixture, err := os.Open("testdata/harnesses/cursor/exchange.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	lines := bufio.NewScanner(fixture)
	var opened acpOpenedChoices
	for lines.Scan() {
		var frame struct {
			ID     int
			Result json.RawMessage
		}
		if err := json.Unmarshal(lines.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		if frame.ID == 2 && len(frame.Result) != 0 {
			if err := json.Unmarshal(frame.Result, &opened); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	profile := harnessProfileOf("cursor")
	if profile == nil || profile.steering || HarnessDefaultMode("cursor") != "agent" {
		t.Fatalf("Cursor profile = %+v", profile)
	}
	options, _ := opened.choices()
	session := acpSession{harness: "cursor", config: options}
	models := session.selectConfig("model")
	if !models.offers("default[]") || !models.offers("gpt-6.2-sol[context=272k,reasoning=medium,fast=false]") ||
		models.offers("composer-2.5[fast=true]") {
		t.Fatal("Cursor did not filter the models in the recorded session")
	}
}

func TestCursorHomeIsPrivateAndUsesAnEnvironmentReference(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	launch := adapterLaunch{Harness: "cursor", SignIn: &harnessSignIn{Home: home, APIKey: "fixture-cursor-key"},
		Tools: &acpToolServer{Command: "/tool", Args: []string{"mcp", "/socket"}, Ticket: "fixture-tool-ticket"}}
	env, ok := guardEnvironment(nil, launch)
	methodEnv, methodOK := methodEnvironment(launch)
	if !ok || !methodOK {
		t.Fatal("The guard refused the Cursor key launch.")
	}
	env = append(env, methodEnv...)
	if environmentValue(env, "CURSOR_API_KEY") != launch.SignIn.APIKey ||
		environmentValue(env, "AGENT_CLI_CREDENTIAL_STORE") != "memory" {
		t.Fatal("The key launch did not use Cursor's memory store.")
	}
	if environmentValue(env, "LGTM_TOOLS_TICKET") != launch.Tools.Ticket {
		t.Fatal("The Cursor launch did not supply the ticket its configuration expands.")
	}
	var alias string
	for level := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY; level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS; level++ {
		if err := prepareCursorLaunch(launch, level); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(home, "cli-config.json"))
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			ApprovalMode string
			Attribution  map[string]bool
			Permissions  struct{ Allow []string }
		}
		if err := json.Unmarshal(raw, &config); err != nil {
			t.Fatal(err)
		}
		name, err := os.ReadFile(filepath.Join(home, cursorServerNameFile))
		if err != nil {
			t.Fatal(err)
		}
		if alias == "" {
			alias = string(name)
		}
		allow := []string{"Mcp(" + alias + ":*)"}
		index := int(level - linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
		if config.ApprovalMode != []string{"allowlist", "allowlist", "allowlist", "auto-review", "unrestricted"}[index] ||
			len(config.Attribution) != 2 || config.Attribution["attributeCommitsToAgent"] || config.Attribution["attributePRsToAgent"] {
			t.Fatalf("level %v: %s", level, raw)
		}
		if index == 2 {
			allow = slices.Insert(allow, 0, "Write(**)")
		}
		if !slices.Equal(config.Permissions.Allow, allow) || string(name) != alias {
			t.Fatalf("level %v: %v", level, config.Permissions.Allow)
		}
	}
	for _, filename := range []string{cursorConfigName, cursorMCPName, cursorServerNameFile} {
		path := filepath.Join(home, filename)
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s is not private (%v).", filename, err)
		}
		file, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(file), launch.SignIn.APIKey) || strings.Contains(string(file), launch.Tools.Ticket) {
			t.Fatalf("%s could not be read or contained a raw secret (%v).", filename, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(home, "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	loader, err := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json"))
	if err != nil || !bytes.Equal(loader, raw) {
		t.Fatalf("The pinned loader cannot read the private tool configuration (%v).", err)
	}
	var config struct {
		MCPServers map[string]struct{ Env map[string]string }
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	if len(config.MCPServers) != 1 {
		t.Fatalf("servers = %v", config.MCPServers)
	}
	for name, server := range config.MCPServers {
		if name != alias || len(name) != 37 || server.Env["LGTM_TOOLS_TICKET"] != "${"+toolsTicketVariable+"}" {
			t.Fatalf("tool server = %s %+v", name, server)
		}
	}
	launch.Tools = nil
	if err := prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".cursor", cursorMCPName)); !os.IsNotExist(err) {
		t.Fatalf("A launch without tools kept a server configuration (%v).", err)
	}
}

func TestCursorReportsNoTurnUsageRows(t *testing.T) {
	t.Parallel()
	count := float64(10)
	rows := turnUsageRows(cursorHarness, []acpQuotaRow{{Model: "default[]", TokenCount: &acpQuotaCount{InputTokens: &count}}})
	if len(rows) != 0 {
		t.Fatalf("Cursor reported token usage: %v.", rows)
	}
}

func TestCursorLoginEnvironmentIsIsolated(t *testing.T) {
	t.Parallel()
	description := describer{stateDir: t.TempDir()}
	launch, cleanup, err := description.withDescriptionHome(t.Context(), adapterLaunch{Harness: cursorHarness, Args: []string{"login"}})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(false)
	home := launch.SignIn.Home
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("The login did not receive an empty private directory (%v).", err)
	}
	source := []string{"HOME=/owner", "PATH=/bin", "CURSOR_CONFIG_DIR=/owner/cursor", "CURSOR_API_KEY=owner-key",
		"XDG_CONFIG_HOME=/owner/config", "NODE_OPTIONS=owner-options", "NO_BROWSER=0"}
	source = append(source, AgentEnvironment([]string{"NODE_OPTIONS=owner-options"})...)
	env, ok := guardEnvironment(source, launch)
	if !ok {
		t.Fatal("The guard refused Cursor's login environment.")
	}
	for key, want := range map[string]string{"HOME": home, "CURSOR_CONFIG_DIR": home, "CURSOR_DATA_DIR": home,
		"CURSOR_API_KEY": "", "NODE_OPTIONS": "", "NO_BROWSER": "1", "NO_OPEN_BROWSER": "1", "AGENT_CLI_CREDENTIAL_STORE": "file"} {
		if got := environmentValue(env, key); got != want {
			t.Errorf("%s = %q, want %q.", key, got, want)
		}
	}
	dir := ""
	if runtime.GOOS == "linux" {
		dir = filepath.Join(home, "xdg")
	}
	if got := environmentValue(env, "XDG_CONFIG_HOME"); got != dir {
		t.Fatalf("XDG_CONFIG_HOME = %q, want %q.", got, dir)
	}
}

func TestCursorRoleBlockPrecedesTheFirstPromptOfEachProgram(t *testing.T) {
	t.Parallel()
	s := &acpSession{harness: "cursor", setup: acpSessionSetup{Instructions: "Use the test fixture."}}
	original := []map[string]string{{"type": "text", "text": "Check the output."}}
	blocks := s.cursorPromptBlocks(original)
	if len(blocks) != 2 || blocks[0]["text"] != "[Role instructions] Use the test fixture." ||
		blocks[1]["text"] != "Check the output." {
		t.Fatalf("First prompt = %v.", blocks)
	}
	s.cursorRoleSent.Store(true)
	if blocks := s.cursorPromptBlocks(original); len(blocks) != 1 || blocks[0]["text"] != "Check the output." {
		t.Fatalf("Later prompt = %v.", blocks)
	}
	resumed := &acpSession{harness: "cursor", setup: acpSessionSetup{Instructions: "Use the test fixture.", ResumeID: "saved-session"}}
	if blocks := resumed.cursorPromptBlocks(original); len(blocks) != 2 || blocks[0]["text"] != "[Role instructions] Use the test fixture." {
		t.Fatalf("Resumed prompt = %v.", blocks)
	}
}

func TestCursorVendorArchivesPreserveTheirRuntimeLayout(t *testing.T) {
	t.Parallel()
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true},
		{OS: "linux", Arch: "arm64", GNU: true},
		{OS: "darwin", Arch: "arm64"},
	} {
		pin, ok := cursorPinForPlatform(platform)
		if !ok || pin.Member != "dist-package/cursor-agent" || pin.Version != "2026.12.02-5c6ebdc" {
			t.Fatalf("%v has no vendor pin.", platform)
		}
		names := map[string]bool{}
		for _, member := range pin.Extras {
			names[member.Stored] = true
		}
		for _, name := range []string{"node", "index.js", "node_modules/piscina/package.json"} {
			if !names[name] {
				t.Errorf("%v needs %s.", platform, name)
			}
		}
	}
}

func TestCursorArchivePublishesOnlyPinnedNestedMembers(t *testing.T) {
	t.Parallel()
	const asset = "agent-cli-package.tar.gz"
	program, module := []byte("stand-in launcher"), []byte("stand-in module")
	archive := makeAdapterFixtureArchive(t, asset, []adapterFixtureMember{
		{name: "dist-package/cursor-agent", data: program},
		{name: "dist-package/node_modules/example/index.js", data: module},
		{name: "dist-package/package-build.js", data: []byte("unused build helper")},
	})
	cache := adapterCache{root: filepath.Join(t.TempDir(), "cursor"), part: &adapterPart{
		Asset: asset, Version: cursorRelease, ArchiveSHA256: sha256.Sum256(archive), Nested: true,
		Member: "dist-package/cursor-agent", Stored: "cursor-agent", MemberSHA256: sha256.Sum256(program), MemberSize: int64(len(program)),
		Extras: []adapterPartMember{{Member: "dist-package/node_modules/example/index.js",
			Stored: "node_modules/example/index.js", SHA256: sha256.Sum256(module), Size: int64(len(module))}},
	}, openArchive: func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive)), nil
	}}
	t.Cleanup(func() { _ = removeAdapterTree(cache.root) })
	launch, err := cache.resolve(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Dir(launch.Program)
	modulePath := filepath.Join(entry, "node_modules", "example", "index.js")
	if len(launch.Members) != 2 || launch.Members[modulePath] != sha256.Sum256(module) {
		t.Fatal("The cache did not publish the pinned nested module.")
	}
	if _, err := os.Stat(filepath.Join(entry, "package-build.js")); !os.IsNotExist(err) {
		t.Fatalf("The cache published an unpinned file (%v).", err)
	}
	if err := os.Chmod(filepath.Dir(modulePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.resolve(t.Context(), false); err == nil {
		t.Fatal("The cache accepted a writable directory in a published runtime.")
	}
}
