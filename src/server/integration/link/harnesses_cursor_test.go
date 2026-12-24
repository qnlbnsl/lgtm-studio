package linktest

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const (
	cursorKey     = "fixture-cursor-key"
	cursorVersion = "2026.11.19-f005e9d"
	cursorDefault = "default[]"
)

type cursorRecording struct {
	options   []map[string]any
	fastModel string
	fastNames []string
	claude    string
	openAI    string
	endText   string
}

func readCursorRecording(t *testing.T) cursorRecording {
	t.Helper()
	path := filepath.Join("..", "..", "..", "runner", "internal", "agents", "testdata", "harnesses", "cursor", "exchange.jsonl")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var result cursorRecording
	var ended bool
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var frame struct {
			ID     int
			Result struct {
				Config     []map[string]any `json:"configOptions"`
				StopReason string           `json:"stopReason"`
			}
			Params struct {
				Update struct {
					Kind    string `json:"sessionUpdate"`
					Content struct{ Text string }
				}
			}
		}
		if err := json.Unmarshal(lines.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		switch {
		case frame.ID == 2 && len(frame.Result.Config) != 0:
			result.options = frame.Result.Config
		case frame.Params.Update.Kind == "agent_message_chunk":
			result.endText = frame.Params.Update.Content.Text
		case frame.ID == 3 && frame.Result.StopReason != "":
			ended = frame.Result.StopReason == "end_turn"
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	for _, config := range result.options {
		if config["id"] != "model" {
			continue
		}
		options, _ := config["options"].([]any)
		for _, entry := range options {
			option, _ := entry.(map[string]any)
			id, _ := option["value"].(string)
			name, _ := option["name"].(string)
			switch {
			case strings.Contains(id, "fast=true"):
				result.fastModel = id
				result.fastNames = append(result.fastNames, name)
			case result.claude == "" && strings.HasPrefix(id, "claude-"):
				result.claude = id
			case result.openAI == "" && strings.HasPrefix(id, "gpt-"):
				result.openAI = id
			}
		}
	}
	if result.fastModel == "" || result.claude == "" || result.openAI == "" || result.endText == "" || !ended {
		t.Fatal("The Cursor recording must contain fast and upstream models and a completed turn with text.")
	}
	return result
}

type cursorFixture struct {
	*signInFixture
	machine   *signInMachine
	recording cursorRecording
	repo      string
	ownerAuth string
	keyID     string
	// sessionID is the account that the terminal signed in. A lead starts on it by the owner's own
	// choice, because Models approves no Cursor lead (issue 2138).
	sessionID string
}

func newCursorFixture(t *testing.T, plan func(*linkv1.StartAgent) [][]sprintSevenAction) *cursorFixture {
	t.Helper()
	f := &cursorFixture{signInFixture: newSignInFixture(t), recording: readCursorRecording(t)}
	m := &signInMachine{f: f.signInFixture, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	f.machine = m
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	t.Cleanup(func() {
		if t.Failed() {
			m.log.mu.Lock()
			t.Logf("The Cursor machine's runner log:\n%s", m.log.text.String())
			m.log.mu.Unlock()
		}
	})
	m.home = m.opts.Getenv("HOME")
	m.root, m.scripts, m.markers = filepath.Join(m.home, "repos"), filepath.Join(m.home, "scripts"), filepath.Join(m.home, "marks")
	bin := filepath.Join(m.home, "bin")
	for _, dir := range []string{m.root, m.scripts, m.markers, bin} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{".gemini/settings.json", ".gemini/GEMINI.md", ".gemini/extensions/example/settings.json", ".gemini/mcp.json", ".gemini/oauth_creds.json"} {
		writeCursorFixtureFile(t, filepath.Join(m.home, path), []byte("{}"))
	}
	f.ownerAuth = filepath.Join(m.home, ".config", "cursor", "auth.json")
	if runtime.GOOS != "linux" {
		f.ownerAuth = filepath.Join(m.home, ".cursor", "auth.json")
	}
	writeCursorFixtureFile(t, f.ownerAuth, []byte(cursorOwnerDocument))
	if err := os.WriteFile(filepath.Join(bin, "cursor-agent"), []byte("#!/bin/sh\nprintf '%s\\n' '"+cursorVersion+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := m.opts.Getenv
	m.opts.Getenv = func(name string) string {
		if name == "PATH" {
			return bin
		}
		return getenv(name)
	}

	f.writeConfig(t, "describe", nil)
	m.relay = startRelayWithControls(t, f.server.Link(), relayControls{beforeReply: func(_ context.Context, frame *linkv1.OpenResponse) bool {
		command := frame.GetCommand()
		start := command.GetStartAgent()
		if start == nil {
			return true
		}
		id := command.GetId()
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.commands[id]; ok {
			return true
		}
		var turns [][]sprintSevenAction
		if plan != nil {
			turns = plan(start)
		}
		if err := f.storeConfig(id, turns); err != nil {
			m.failed = true
		}
		m.starts = append(m.starts, id)
		m.commands[id] = start
		return true
	}})
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	m.id = join(t, f.page, m.opts, m.relay.address)
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 8)
	approve(t, f.page, m.id, "Cursor fixture")
	m.run = startRunner(t, m.opts)
	waitForClient(t, f.page, m.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	f.repo = m.addRepository(t)
	waitFor(t, filesWait, "the Cursor stand-in in machine inventory", func() bool {
		rows, _ := snapshot(t, f.page)
		for _, row := range rows {
			if row.GetId() == m.id && slices.ContainsFunc(row.GetHarnesses(), func(h *webv1.InstalledHarness) bool {
				return h.GetHarness() == "cursor" && h.GetVersion() == cursorVersion
			}) {
				return true
			}
		}
		return false
	})
	return f
}

const cursorOwnerDocument = `{"accessToken":"fixture-cursor-owner-access"}`

func writeCursorFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeLifecycleFile(path, data); err != nil {
		t.Fatal(err)
	}
}

func (f *cursorFixture) writeConfig(t *testing.T, id string, turns [][]sprintSevenAction) {
	t.Helper()
	if err := f.storeConfig(id, turns); err != nil {
		t.Fatal(err)
	}
}

func (f *cursorFixture) storeConfig(id string, turns [][]sprintSevenAction) error {
	cfg := struct {
		sprintSevenConfig
		KeyDigest  string           `json:"cursor_key_sha256"`
		CheckLogin bool             `json:"cursor_check_login"`
		AgentFiles filesStandInPart `json:"agent_files"`
	}{KeyDigest: signInDigest(cursorKey), CheckLogin: true}
	cfg.Options = f.recording.options
	cfg.Version, cfg.SessionID = cursorVersion, "cursor-"+id
	cfg.Journal = f.machine.marker(id, "journal")
	if id != "describe" {
		// Each start reports its Cursor folder (agent_files_cursor_test.go).
		cfg.AgentFiles.Report = f.machine.marker(id, "files.json")
		cfg.Marks = f.machine.marker(id, "")
		if turns == nil {
			turns = [][]sprintSevenAction{{sevenText(f.recording.endText)}}
		}
		cfg.Turns = turns
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return writeLifecycleFile(filepath.Join(f.machine.scripts, id+".json"), body)
}

func (f *cursorFixture) addKey(t *testing.T) *webv1.HarnessDescription {
	t.Helper()
	reply, err := f.signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{
		Harness: "cursor", Name: "Cursor fixture key",
		Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: cursorKey},
	}))
	if err != nil {
		t.Fatal(err)
	}
	f.keyID = reply.Msg.GetSignIn().GetId()
	return f.waitChoices(t, f.keyID)
}

// addSession adds a Cursor account that the stand-in's terminal signs in.
func (f *cursorFixture) addSession(t *testing.T) {
	t.Helper()
	added, err := f.signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{Harness: "cursor", Name: "Cursor fixture terminal", SyncSession: true}))
	if err != nil {
		t.Fatal(err)
	}
	f.sessionID = added.Msg.GetSignIn().GetId()
	started, err := f.signIns.StartMachineSignIn(t.Context(), keyed(&webv1.StartMachineSignInRequest{
		SignInId: f.sessionID, RunnerId: f.machine.id, Method: webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL}))
	if err != nil {
		t.Fatalf("The Cursor terminal did not start (%v).", err)
	}
	attempt := started.Msg.GetAttempt().GetId()
	if _, err := f.signIns.SendSignInInput(t.Context(), keyed(&webv1.SendSignInInputRequest{
		AttemptId: attempt, Sequence: 1, Data: []byte("\r")})); err != nil {
		t.Fatalf("The Cursor terminal did not take the owner's input (%v).", err)
	}
	waitFor(t, signInWait, "the Cursor terminal to sign in", func() bool {
		return f.signIn(t, f.sessionID).GetAttempt().GetState() == attemptSignedIn
	})
	seedOwnerProfile(t, f.db, f.sessionID, f.machine.id)
}

func (f *cursorFixture) waitChoices(t *testing.T, signInID string) *webv1.HarnessDescription {
	t.Helper()
	id := f.machine.id
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: id})); err != nil {
		t.Fatalf("The Cursor harness scan could not be requested (%s).", connect.CodeOf(err))
	}
	ctx, cancel := fixtureContext(t, filesWait)
	defer cancel()
	watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
	if err != nil {
		t.Fatalf("The harness choices watch could not open (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	last := "the scan did not produce a Cursor choice"
	for watch.Receive() {
		choices := watch.Msg().GetAll().GetChoices()
		if choice := watch.Msg().GetSaved(); choice != nil {
			choices = []*webv1.HarnessChoice{choice}
		}
		for _, choice := range choices {
			if choice.GetRunnerId() != id || choice.GetHarness() != "cursor" {
				continue
			}
			if choice.Result == nil {
				last = "Cursor appeared in inventory, but the description did not arrive"
				continue
			}
			if choice.GetSignInId() != signInID {
				last = "the Cursor description did not use the selected sign-in"
				continue
			}
			description := choice.GetDescription()
			if !description.GetSignedIn() {
				last = "the Cursor description did not sign in (failure " + choice.GetFailure().String() + ")"
				continue
			}
			return description
		}
	}
	info, err := os.Stat(f.machine.marker("describe", "journal"))
	t.Fatalf("The harness choices watch ended (%s). Last step: %s. The Cursor stand-in received protocol requests: %t.",
		connect.CodeOf(watch.Err()), last, err == nil && info.Size() > 0)
	return nil
}

func (f *cursorFixture) projectRequest(goal, model string, level webv1.PermissionLevel) *webv1.CreateProjectRequest {
	req := &webv1.CreateProjectRequest{
		RunnerId: f.machine.id, RepositoryId: f.repo, Goal: goal, Harness: "cursor",
		SignInId: &f.keyID, PermissionLevel: &level,
	}
	if model != "" {
		req.ModelId = &model
	}
	return req
}

func (f *cursorFixture) createProject(t *testing.T, goal string, level webv1.PermissionLevel) *webv1.CreateProjectResponse {
	t.Helper()
	var project *webv1.CreateProjectResponse
	waitFor(t, signInWait, "the machine to accept the Cursor project", func() bool {
		request := f.projectRequest(goal, "", level)
		mode := webv1.RunMode_RUN_MODE_ACP
		request.SignInId, request.OwnerHarnessDefault, request.RunMode = &f.sessionID, true, &mode
		reply, err := f.projects.CreateProject(t.Context(), keyed(request))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("The Cursor project did not start a lead (%v).", err)
		}
		project = reply.Msg
		return true
	})
	return project
}

// TestCursorPairedFastModels tests the recorded opening choices, their New Project
// menu, and the server's refusal to start a lead on a hidden model.
func TestCursorPairedFastModels(t *testing.T) {
	t.Parallel()
	f := newCursorFixture(t, nil)
	description := f.addKey(t)
	if description.GetAdapterVersion() != cursorVersion || len(description.GetDefaultModelEfforts()) != 0 {
		t.Fatal("Cursor did not report the recorded version with an empty effort menu.")
	}
	var hasDefault bool
	modelNames := []string{"Harness default"}
	for _, model := range description.GetModels() {
		if strings.Contains(model.GetId(), "fast=true") || len(model.GetEfforts()) != 0 {
			t.Fatalf("An invalid Cursor choice reached the server: %v.", model)
		}
		hasDefault = hasDefault || model.GetId() == cursorDefault
		label := model.GetLabel()
		if label == "" {
			label = model.GetId()
		}
		modelNames = append(modelNames, label)
	}
	if !hasDefault {
		t.Fatal("The signed-in Cursor description omitted its default model.")
	}
	f.browser(t, "Only offered models appear in New Project", `
  await page.evaluate((machine) => window.lgtm.act.openDialog({ type: 'new-project', machine }), process.env.CURSOR_FIXTURE_MACHINE);
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  // A value picker is named by its shown value followed by the name of its setting.
  const harness = dialog.getByRole('button', { name: / \(Harness\)$/ });
  await harness.click();
  await page.getByRole('menuitemradio', { name: 'Cursor', ...exact }).click();
  await expect(harness).toHaveAccessibleName('Cursor (Harness)');
  await expect(dialog.getByRole('button', { name: 'Effort (Effort)', ...exact })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Model (Model)', ...exact }).click();
  await expect(page.getByRole('menuitemradio')).toHaveText(JSON.parse(process.env.CURSOR_OFFERED_MODELS));
  for (const forbidden of JSON.parse(process.env.CURSOR_FAST_MODELS)) {
    await expect(page.getByRole('menuitemradio', { name: forbidden, ...exact })).toHaveCount(0);
  }
`, "CURSOR_OFFERED_MODELS="+cursorJSON(t, modelNames), "CURSOR_FAST_MODELS="+cursorJSON(t, f.recording.fastNames))

	_, err := f.projects.CreateProject(t.Context(), keyed(f.projectRequest("Reject the fast model.", f.recording.fastModel,
		webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "selected agent choice is not available") {
		t.Fatalf("The fast model did not get the unavailable choice refusal (%v).", err)
	}
	if f.machine.startCount() != 0 {
		t.Fatal("The refused model reached the runner in a start.")
	}
}

func cursorJSON(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func (f *cursorFixture) browser(t *testing.T, action, steps string, env ...string) {
	t.Helper()
	const setup = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  page.setDefaultTimeout(10_000);
  await signIn(page);
  const skipSetup = page.getByRole('button', { name: 'Skip setup', ...exact });
  await expect(page.getByRole('heading', { name: 'Needs attention', ...exact }).or(skipSetup).first()).toBeVisible();
  if (await skipSetup.isVisible()) {
    await skipSetup.click();
    await expect(page).toHaveURL(/#\/home$/);
  }
`
	const cleanup = `
} finally {
  await browser?.close();
  await closeBridge();
}
`
	env = append(env, "CURSOR_FIXTURE_MACHINE="+f.machine.id)
	runPairedBrowser(t, f.server.URL, action, setup+steps+cleanup, env...)
}

// This check starts a browser and runs a guarded terminal plus a guarded lead.
func TestCursorPairedKeyAndTerminal(t *testing.T) {
	t.Parallel()
	f := newCursorFixture(t, nil)
	f.browser(t, "Add a Cursor key and run agent login from the terminal", `
  // The registry of agents is on the public network. A registry without Cursor leaves the account
  // to Studio's own dialog, with its key and its terminal.
  await page.route('**/lgtm.v1.SignInService/ListRegistryAgents', (route) => {
    const contentType = route.request().headers()['content-type'];
    return route.fulfill({ contentType, body: contentType.includes('json') ? '{}' : '' });
  });
  await page.goto('/#/harnesses');
  const cursor = page.getByRole('region', { name: 'Cursor', ...exact });
  const add = cursor.getByRole('button', { name: 'Add account', ...exact });
  const dialog = page.getByRole('dialog', { name: 'Add account · Cursor', ...exact });
  await add.click();
  await dialog.getByLabel('Kind', exact).selectOption({ label: 'Key' });
  await dialog.getByLabel('Name', exact).fill('Cursor fixture key');
  await dialog.getByLabel('Cursor key', exact).fill(process.env.CURSOR_FIXTURE_KEY);
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
  await expect(dialog).toHaveCount(0);

  await add.click();
  await dialog.getByLabel('Kind', exact).selectOption({ label: 'Subscription' });
  await dialog.getByLabel('Name', exact).fill('Cursor fixture terminal');
  await dialog.getByLabel('Machine', exact).selectOption(process.env.CURSOR_FIXTURE_MACHINE);
  const started = page.waitForResponse(
    response => new URL(response.url()).pathname === '/lgtm.v1.SignInService/StartMachineSignIn',
    { timeout: 15000 },
  );
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  expect((await started).ok(), 'The server must accept the Cursor terminal attempt.').toBe(true);
  const terminal = dialog.getByRole('region', { name: 'Sign-in terminal', ...exact });
  await expect(terminal, 'The browser must open the Cursor terminal.').toBeVisible();
  const address = 'http://127.0.0.1/cursor-fixture-login';
  await expect(dialog.getByRole('link', { name: address, ...exact }), 'The terminal must render the relayed address as a link.').toHaveAttribute('href', address);
  const keys = terminal.locator('.xterm-helper-textarea');
  await expect(keys, 'The Cursor terminal must accept the owner’s input.').toBeEnabled();
  await keys.press('Enter');
  await expect(dialog.getByRole('status'), 'The server must record the session produced by the Cursor login.').toContainText('Signed in.', { timeout: 15000 });
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
`, "CURSOR_FIXTURE_KEY="+cursorKey)

	var terminalID string
	for _, record := range signInsOf(t, f.signIns) {
		switch record.GetName() {
		case "Cursor fixture terminal":
			terminalID = record.GetId()
		case "Cursor fixture key":
			f.keyID = record.GetId()
		}
	}
	if terminalID == "" || f.keyID == "" {
		t.Fatal("The server did not expose both Cursor accounts after sign-in.")
	}
	// The website stores a subscription as one session that the server hands to its machines.
	stored := scalar[int64](t, f.db, `SELECT count(*) FROM sign_ins
WHERE id = $1 AND sync_session AND has_token AND document_revision = 1`, terminalID)
	delivered := scalar[int64](t, f.db, `SELECT count(*) FROM sign_in_machines
WHERE sign_in_id = $1 AND machine_id = $2 AND session_revision = 1`, terminalID, f.machine.id)
	if stored != 1 || delivered != 1 {
		t.Fatalf("Cursor terminal sign-in stored %d shared sessions at revision 1 and recorded %d on its machine.", stored, delivered)
	}

	f.prefer(t, terminalID, f.machine.id, true)
	f.waitChoices(t, terminalID)
	f.prefer(t, f.keyID, f.machine.id, true)
	f.waitChoices(t, f.keyID)
	f.sessionID = terminalID
	seedOwnerProfile(t, f.db, terminalID, f.machine.id)
	project := f.createProject(t, "Check the Cursor launch settings.", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
	lead := project.GetLeadAgentId()
	start, _ := f.machine.latestStart(t, lead, 0)
	f.idle(t, lead, "the Cursor lead to complete its recorded turn")
	f.machine.waitMarker(t, start, "cursor-launch.json")
	observation := readSprintSevenFile[struct {
		KeyDigest       string `json:"key_sha256"`
		ConfigDir       string `json:"config_dir"`
		XDG             string `json:"xdg_config_home"`
		CredentialStore string `json:"credential_store"`
		AuthFileAbsent  bool   `json:"auth_file_absent"`
	}](t, f.machine.marker(start, "cursor-launch.json"))
	// The runner's TestCursor tests cover a launch with a key, because no Cursor lead starts on one.
	if observation.KeyDigest != signInDigest("") || observation.CredentialStore != "file" || observation.AuthFileAbsent {
		t.Fatalf("The lead did not use the terminal's session from its private file store without the key: %+v.", observation)
	}
	home := f.machine.agentHome(lead)
	requireInside(t, observation.ConfigDir, f.machine.opts.StateDir, "The Cursor configuration directory")
	if observation.ConfigDir != home {
		t.Fatal("Cursor did not use the lead's harness home.")
	}
	if runtime.GOOS == "linux" && observation.XDG != filepath.Join(home, "xdg") {
		t.Fatal("Cursor did not use the lead's private Linux credential directory.")
	}
	config := readSprintSevenFile[cursorCLIConfig](t, filepath.Join(home, "cli-config.json"))
	if config.ApprovalMode != "auto-review" {
		t.Fatalf("Automatic review gave Cursor approval mode %q.", config.ApprovalMode)
	}
	for _, field := range []string{"attributeCommitsToAgent", "attributePRsToAgent"} {
		if value, present := config.Attribution[field]; !present || value {
			t.Fatalf("Cursor did not disable %s.", field)
		}
	}
	name := cursorToolName(t, home)
	// The guide to the tools names the server as this program offers it.
	if prompts := sprintSixCalls(f.machine.journal(t, start), "session/prompt"); len(prompts) == 0 ||
		!strings.Contains(prompts[0].text(t), "The MCP server `"+name+"` offers these tools") {
		t.Error("The guide to the tools does not name Cursor's tool server.")
	}
	if !slices.Contains(config.Permissions.Allow, "Mcp("+name+":*)") {
		t.Fatal("The Cursor tool server lacked its matching allow rule.")
	}
	owner, err := os.ReadFile(f.ownerAuth)
	if err != nil || string(owner) != cursorOwnerDocument {
		t.Fatal("The owner's Cursor file changed during sign-in or launch.")
	}
	f.requireNoSecret(t, cursorKey, []*signInMachine{f.machine}, lead)
	// Rule 17 calls for this assertion once the preflight confirms the actual setting.
	t.Run("UsageStatistics", func(t *testing.T) {
		// Serial. The parent holds the Cursor server slot through this check.
		t.Skip("The Cursor preflight has no confirmed usage statistics setting for the pinned build.")
	})
}

func cursorToolName(t *testing.T, home string) string {
	t.Helper()
	toolFile := readSprintSevenFile[struct {
		Servers map[string]struct{ Env map[string]string } `json:"mcpServers"`
	}](t, filepath.Join(home, "mcp.json"))
	if len(toolFile.Servers) != 1 {
		t.Fatalf("Cursor received %d tool servers, want one.", len(toolFile.Servers))
	}
	for name, tool := range toolFile.Servers {
		if !regexp.MustCompile(`^lgtm-[0-9a-f]{32}$`).MatchString(name) ||
			tool.Env["LGTM_TOOLS_TICKET"] != "${LGTM_TOOLS_TICKET}" {
			t.Fatal("The Cursor tool server lacked its random name or environment reference.")
		}
		return name
	}
	return ""
}

type cursorCLIConfig struct {
	ApprovalMode string
	Attribution  map[string]bool
	Permissions  struct{ Allow []string }
}

func cursorQuestion(method, result, params string) sprintSevenAction {
	var arguments map[string]any
	if err := json.Unmarshal([]byte(params), &arguments); err != nil {
		panic(err)
	}
	return sevenCall(sprintSevenCall{Tool: method, Arguments: arguments, Result: result})
}

// This check starts a browser and changes four levels on a living lead after two turns.
func TestCursorPairedQuestionsPlansAndLevels(t *testing.T) {
	t.Parallel()
	f := newCursorFixture(t, func(_ *linkv1.StartAgent) [][]sprintSevenAction {
		return [][]sprintSevenAction{{
			cursorQuestion("cursor/ask_question", "answer.json", `{
			  "toolCallId":"checks","title":"Cursor checks","questions":[{"id":"checks","prompt":"Which checks?",
			    "allowMultiple":true,"options":[{"id":"vet","label":"Go vet"},{"id":"unit","label":"Unit tests"}]}]
			}`),
			cursorQuestion("cursor/create_plan", "plan.json", `{"toolCallId":"plan","name":"Cursor plan","plan":"Run the selected checks."}`),
			sevenWait("end-first-turn"),
			sevenText("Cursor finished its first turn."),
		}, {sevenText("Cursor received the queued message.")}}
	})
	f.addSession(t)
	project := f.createProject(t, "Check the Cursor thread.", webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
	lead := project.GetLeadAgentId()
	start, _ := f.machine.latestStart(t, lead, 0)

	f.browser(t, "Answer a Cursor question and accept its plan in the thread", `
  await page.goto('/#/p/' + process.env.CURSOR_FIXTURE_PROJECT + '/conversation');
  const question = page.getByRole('group', { name: 'Which checks?', ...exact });
  await question.getByRole('checkbox', { name: 'Go vet', ...exact }).check();
  await question.getByRole('checkbox', { name: 'Unit tests', ...exact }).check();
  await page.getByRole('region', { name: 'Question: Which checks?', ...exact }).getByRole('button', { name: 'Send answer', ...exact }).click();
  const plan = page.getByRole('group', { name: 'Run the selected checks.', ...exact });
  await expect(plan.getByRole('radio', { name: 'Reject plan', ...exact })).toBeVisible();
  await plan.getByRole('radio', { name: 'Accept plan', ...exact }).check();
  await page.getByRole('region', { name: 'Question: Run the selected checks.', ...exact }).getByRole('button', { name: 'Send answer', ...exact }).click();
  // Closing the browser can abort the answer request before the server commits it.
  const answered = page.getByRole('region', { name: 'Answered: Run the selected checks.', ...exact }).getByRole('status').filter({ hasText: 'Accept plan' });
  await expect(answered, 'The server must save the browser’s plan acceptance before the browser closes.').toHaveText('Answered: Accept plan');
`, "CURSOR_FIXTURE_PROJECT="+project.GetProjectId())

	type answer struct {
		Outcome struct {
			Outcome string
			Answers []struct {
				QuestionID        string
				SelectedOptionIDs []string
			}
		}
	}
	picked := readSprintSevenFile[answer](t, f.machine.marker(start, "answer.json")).Outcome
	if picked.Outcome != "answered" || len(picked.Answers) != 1 || picked.Answers[0].QuestionID != "checks" ||
		!slices.Equal(picked.Answers[0].SelectedOptionIDs, []string{"vet", "unit"}) {
		t.Fatalf("Cursor did not receive both option identifiers: %+v.", picked)
	}
	planReply := f.machine.marker(start, "plan.json")
	waitFor(t, filesWait, "the Cursor stand-in to receive the plan acceptance saved by the server", func() bool {
		info, err := os.Stat(planReply)
		return err == nil && info.Size() > 0
	})
	plan := readSprintSevenFile[answer](t, planReply)
	if plan.Outcome.Outcome != "accepted" {
		t.Fatalf("Cursor received plan outcome %q.", plan.Outcome.Outcome)
	}

	const waiting = "Follow up after the first Cursor turn."
	f.send(t, lead, waiting)
	f.log.wait(t, signInWait, "the first Cursor turn to remain active", lead, func(agent *webv1.Agent) bool {
		return agent.GetActiveTurn() != 0
	})
	f.machine.release(t, start, "end-first-turn")
	waitFor(t, filesWait, "the queued Cursor follow-up to begin a new turn", func() bool {
		item := sprintSixItem(f.thread(t, lead), sprintSixUser(waiting))
		return item != nil && item.GetTurn() == item.GetNumber() &&
			item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN
	})
	f.idle(t, lead, "the second Cursor turn to complete")
	journal := f.machine.journal(t, start)
	var promptOrder []string
	for _, frame := range journal {
		switch {
		case frame.Method == "_session/steering" || frame.Method == "session/cancel":
			t.Fatalf("The ordinary follow-up sent %s to Cursor.", frame.Method)
		case frame.Method == "session/prompt":
			promptOrder = append(promptOrder, frame.text(t))
		case frame.Sent:
			promptOrder = append(promptOrder, "turn ended")
		}
	}
	if len(promptOrder) != 4 || promptOrder[1] != "turn ended" || promptOrder[2] != waiting || promptOrder[3] != "turn ended" {
		t.Fatalf("The Cursor prompt and turn ends were out of order: %q.", promptOrder)
	}

	for i, want := range []struct {
		level    webv1.PermissionLevel
		mode     string
		approval string
		writes   bool
	}{
		{webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, "ask", "allowlist", false},
		{webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE, "agent", "allowlist", false},
		{webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, "agent", "allowlist", true},
		{webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, "agent", "auto-review", false},
		{webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, "agent", "unrestricted", false},
	} {
		if i != 0 {
			_, err := f.agents.SetAgentLevel(t.Context(), keyed(&webv1.SetAgentLevelRequest{AgentId: lead, Level: want.level}))
			if err != nil {
				t.Fatalf("Setting Cursor level %s failed (%v).", want.level, err)
			}
			f.log.wait(t, signInWait, "the Cursor level to settle", lead, func(agent *webv1.Agent) bool {
				return agent.GetPermissionLevel() == want.level
			})
		}
		var mode string
		for _, frame := range sprintSixCalls(f.machine.journal(t, start), "session/set_config_option") {
			var option struct {
				ConfigID, Value string
			}
			if err := json.Unmarshal(frame.Params, &option); err != nil {
				t.Fatal(err)
			}
			if option.ConfigID == "mode" {
				mode = option.Value
			}
		}
		config := readSprintSevenFile[cursorCLIConfig](t, filepath.Join(f.machine.agentHome(lead), "cli-config.json"))
		if mode != want.mode || config.ApprovalMode != want.approval ||
			slices.Contains(config.Permissions.Allow, "Write(**)") != want.writes {
			t.Fatalf("Cursor level %s resulted in mode %q, approval %q, rules %v.", want.level, mode, config.ApprovalMode, config.Permissions.Allow)
		}
	}
}

// Models approves Cursor only for a supplementary review on Grok, in an interactive session
// (docs/specs/2026-12-08-models-step-design.md). So Cursor cannot give a change a builder on one
// vendor's model and a reviewer on another's: the owner cannot grant either model, and a lead that
// names one for a worker is refused before any review exists. TestPartThreeBOneVendor checks the vendor rule on the harnesses that can
// review, and the selection package checks the vendor of a model that Cursor passes on.
func TestCursorPairedWorkersNeedAnApprovedModel(t *testing.T) {
	t.Parallel()
	tool := func(name, result, file string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Server: "stand-in-cursor-tool", Tool: name, Result: result, ArgumentsFile: file})
	}
	f := newCursorFixture(t, func(*linkv1.StartAgent) [][]sprintSevenAction {
		return [][]sprintSevenAction{{
			tool("write_end_result", "no-screen-changes", "screens"),
			tool("plan_sprint", "sprint", "plan-sprint"),
			tool("add_tasks", "tasks", "add-task"),
			tool("start_worker", "claude", "start-claude"),
			tool("start_worker", "openai", "start-openai"),
			sevenText("The lead has its answers."),
		}}
	})
	f.addSession(t)
	project := f.createProject(t, "Review a change with a different model vendor.", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
	projectID, lead := project.GetProjectId(), project.GetLeadAgentId()
	leadStart, _ := f.machine.latestStart(t, lead, 0)
	work := lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := work.AgreeEndResult(t.Context(), keyed(&webv1.AgreeEndResultRequest{ProjectId: projectID})); err != nil {
		t.Fatalf("The owner did not agree the end result (%v).", err)
	}
	writeArguments := func(name string, args map[string]any) {
		writeCursorFixtureFile(t, f.machine.marker(leadStart, name), []byte(cursorJSON(t, args)))
	}
	readResult := func(name string) map[string]any {
		f.machine.waitMarker(t, leadStart, name)
		record := readSprintSevenFile[sprintSevenRecord](t, f.machine.marker(leadStart, name))
		var result map[string]any
		if !record.succeeded() || json.Unmarshal([]byte(record.text()), &result) != nil {
			t.Fatalf("Cursor tool %q did not succeed: %s %s.", name, record.Result, record.Error)
		}
		return result
	}
	writeArguments("screens", map[string]any{"screens_change": false})
	writeArguments("plan-sprint", map[string]any{"name": "Vendor check", "goal": "Review the parser."})
	sprintID := partThreeAText(readResult("sprint"), "sprint_id")
	writeArguments("add-task", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Parser", "build", []string{"parser.txt"}),
	}})
	task := partThreeATaskIDs(t, readResult("tasks"))["1.1"]

	grant := func(model, canonical string) error {
		_, err := f.agents.GrantModelOverride(t.Context(), keyed(&webv1.GrantModelOverrideRequest{
			Scope: &webv1.ModelGrantScope{
				PolicyScope: &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ProjectId{ProjectId: projectID}},
				TaskId:      task,
			},
			Selection: &webv1.ModelSelection{Harness: "cursor", ModelId: model, CanonicalModel: canonical, EffortId: "high",
				Effort: webv1.ModelEffort_MODEL_EFFORT_HIGH, LaunchTier: webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD},
			AuthoritySurface: webv1.ModelGrantSurface_MODEL_GRANT_SURFACE_TASK_MODEL_CARD,
		}))
		return err
	}
	if err := grant("grok-4.7-high", "grok-4.7"); err != nil {
		t.Fatalf("The owner could not grant Cursor's approved model (%v).", err)
	}
	for _, worker := range []struct{ name, model string }{{"claude", f.recording.claude}, {"openai", f.recording.openAI}} {
		if err := grant(worker.model, worker.model); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("The owner's grant of the unapproved Cursor model %q returned %v, want invalid_argument.", worker.model, err)
		}
		arguments := modelPolicyWorkerArguments("builder", "Work on the parser.")
		arguments["harness"], arguments["model_id"] = "cursor", worker.model
		writeArguments("start-"+worker.name, arguments)
		f.machine.waitMarker(t, leadStart, worker.name)
		refusal := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNSPECIFIED
		for _, call := range f.machine.relay.sideCalls() {
			request, requestOK := call.request.(*linkv1.CallToolRequest)
			response, responseOK := call.reply.(*linkv1.CallToolResponse)
			if requestOK && responseOK && request.GetAgentId() == lead && request.GetStartWorker().GetModelId() == worker.model {
				refusal = response.GetRefusal().GetKind()
			}
		}
		if refusal != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE {
			t.Fatalf("The Cursor builder on %q got refusal %s, want CHOICE_UNAVAILABLE.", worker.model, refusal)
		}
	}
	f.idle(t, lead, "the lead to finish its turn")
	if count := f.machine.startCount(); count != 1 {
		t.Fatalf("The machine received %d starts, want only the lead's.", count)
	}
}

// This fixture check runs only the stand-in, with no runner, server or browser.
func TestCursorStandInTerminal(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	home := t.TempDir()
	xdg := filepath.Join(home, "xdg")
	command := exec.CommandContext(t.Context(), standIn, "login")
	command.Env = []string{"CURSOR_CONFIG_DIR=" + home, "XDG_CONFIG_HOME=" + xdg, "NO_BROWSER=1"}
	command.Stdin = strings.NewReader("\n")
	output, err := command.CombinedOutput()
	if err != nil || string(output) != "Open http://127.0.0.1/cursor-fixture-login\n" {
		t.Fatalf("The scripted terminal did not show the fixture address (%v).", err)
	}
	folder := filepath.Join(home, ".cursor")
	if runtime.GOOS == "linux" {
		folder = filepath.Join(xdg, "cursor")
	}
	path := filepath.Join(folder, "auth.json")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("The scripted terminal did not write a private credential file (%v).", err)
	}
	document := readSprintSevenFile[struct{ AccessToken string }](t, path)
	if document.AccessToken != "fixture-cursor-terminal-access" {
		t.Fatal("The scripted terminal did not write the fixture credential.")
	}
}

func TestCursorStandInRecording(t *testing.T) {
	t.Parallel()
	recording := readCursorRecording(t)
	standIn := buildSprintSixStandIn(t, t.TempDir())
	cfg := sprintSevenConfig{Turns: [][]sprintSevenAction{{sevenText(recording.endText)}}}
	cfg.Version, cfg.SessionID, cfg.Options = cursorVersion, sprintSixSession, recording.options
	driver := startSprintSevenDriver(t, standIn, cfg, nil)
	driver.result(driver.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	var opening struct {
		SessionID     string
		ConfigOptions []map[string]any
	}
	driver.result(driver.send("session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}}), &opening)
	if opening.SessionID != sprintSixSession || cursorJSON(t, opening.ConfigOptions) != cursorJSON(t, recording.options) {
		t.Fatal("The stand-in did not return the recorded Cursor model and mode choices.")
	}
	prompt := driver.prompt("Replay the recorded final response.")
	driver.chunk(recording.endText)
	if got := driver.stopReason(prompt); got != "end_turn" {
		t.Fatalf("The recorded Cursor turn ended with %q.", got)
	}
}
