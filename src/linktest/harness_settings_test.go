package linktest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// H9 and H11. The website can read the saved lead preselection and the four scanned
// paths. A request without a model uses the harness default when the registry has no
// offered choice and the sign-in has no model.
func TestHarnessSettingsDefaultsAndPaths(t *testing.T) {
	f := newFilesFixture(t, false)
	m := f.m
	settings := harnessSettingsPage(f)
	want := &webv1.HarnessSettings{
		LeadHarness: proto.String("claude"), LeadModelId: proto.String("standard"), LeadEffortId: proto.String("low"),
		Harnesses: []*webv1.HarnessDefault{{
			Harness: "claude", ModelId: proto.String("fixture-model"), EffortId: proto.String("high"), RunMode: webv1.RunMode_RUN_MODE_ACP,
		}},
	}
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: want})); err != nil {
		t.Fatal(err)
	}
	watch, err := settings.WatchHarnessSettings(t.Context(), connect.NewRequest(&webv1.WatchHarnessSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Harness settings watch closed before the snapshot: %v.", watch.Err())
	}
	rows := watch.Msg().GetAll().GetSettings()
	if len(rows) != 1 {
		t.Fatalf("Harness settings watch gave %d records, want one.", len(rows))
	}
	lead := rows[0]
	if lead.GetLeadHarness() != "claude" || lead.GetLeadModelId() != "standard" || lead.GetLeadEffortId() != "low" {
		t.Fatalf("Lead preselection is %q/%q/%q, want claude/standard/low.",
			lead.GetLeadHarness(), lead.GetLeadModelId(), lead.GetLeadEffortId())
	}

	for program, version := range map[string]string{"agy": "1.5.23", "cursor-agent": "2026.11.20-abc1234"} {
		path := filepath.Join(m.home, "bin", program)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' '"+version+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m.rescan(t)
	for harness, program := range map[string]string{"claude": "claude", "codex": "codex", "antigravity": "agy", "cursor": "cursor-agent"} {
		wantPath := filepath.Join(m.home, "bin", program)
		waitFor(t, filesWait, "the scanned "+harness+" path on WatchClients", func() bool {
			row := settingsInventory(t, f, m.id, harness)
			return row.GetVersion() != "" && row.GetPath() == wantPath
		})
	}

	repository := settingsRepository(t, m)
	explicit, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
		ClientId: m.id, RepositoryId: repository, Goal: "Use the lead preselection",
		Harness: lead.GetLeadHarness(), ModelId: lead.LeadModelId, EffortId: lead.LeadEffortId,
	}))
	if err != nil {
		t.Fatal(err)
	}
	requireSettingsStart(t, m, explicit.Msg.GetLeadAgentId(), "claude", "standard", "low")
	f.idle(t, explicit.Msg.GetLeadAgentId(), "the lead using the preselection")

	_, fallback := m.createProject(t, repository, "Use the harness default", "claude")
	_, start := requireSettingsStart(t, m, fallback, "claude", "fixture-model", "high")
	if signIn := f.signIn(t, start.GetSignInId()); signIn == nil || signIn.GetDefaultModelId() != "" {
		t.Fatal("The start must use a sign-in without a default model to prove the harness fallback.")
	}
	f.idle(t, fallback, "the lead using the harness default")
}

// H10. A medium builder uses first the global row, then the project row. Reset
// restores inheritance, and the lead's proposal activates only after approval.
// The scripted lead waits between cases so each saved row has committed before its next worker.
// The two leads and seven successive worker starts can take longer than 20 seconds.
func TestHarnessSettingsModelAssignments(t *testing.T) {
	f := newFilesFixture(t, false)
	m := f.m
	settings := harnessSettingsPage(f)
	interactive := &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
		Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
		InteractiveSupport: webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE,
	}}}
	saved, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: interactive}))
	if err != nil {
		t.Fatalf("Saving Interactive for Claude on the fixture machine failed: %v.", err)
	}
	if !slices.ContainsFunc(saved.Msg.GetSettings().GetHarnesses(), func(row *webv1.HarnessDefault) bool {
		return row.GetHarness() == "claude" && row.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE &&
			row.GetInteractiveSupport() == webv1.InteractiveSupport_INTERACTIVE_SUPPORT_AVAILABLE
	}) {
		// The fixture machine runs Claude Code on Linux, which the client offers in interactive mode.
		t.Fatalf("Claude's saved mode should be Interactive on the fixture machine that offers it: %v.", saved.Msg.GetSettings())
	}
	// The assignment cases start scripted agents through the Agent Client Protocol.
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{Settings: &webv1.HarnessSettings{}})); err != nil {
		t.Fatalf("Restoring the default harness settings before the assignment cases failed: %v.", err)
	}
	builder := func(model, effort string) *webv1.ModelRow {
		row := &webv1.ModelRow{Harness: "claude", Role: "builder", Complexity: "medium"}
		if model != "" {
			row.Choices = []*webv1.ModelChoice{{ModelId: model, EffortId: effort}}
		}
		return row
	}
	save := func(project *string, model, effort string) {
		t.Helper()
		base := settingsModelTable(t, settings, project).GetRevision()
		if _, err := settings.SaveModelRow(t.Context(), keyed(&webv1.SaveModelRowRequest{
			ProjectId: project, BaseRevision: base, Row: builder(model, effort),
		})); err != nil {
			t.Fatal(err)
		}
	}
	m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		worker := func(name string) sprintSevenAction {
			return sevenCall(sprintSevenCall{Tool: "start_worker", Result: name,
				Arguments: sprintSevenStartArguments("builder", name, map[string]any{"complexity": "medium"})})
		}
		switch openingGoal(start) {
		case "Change the builder assignment":
			return [][]sprintSevenAction{{
				worker("shipped"), sevenWait("release-global"), worker("global"), sevenWait("release-local"), worker("local"),
				sevenWait("release-reset"), worker("reset"),
				sevenCall(sprintSevenCall{Tool: "propose_models", Result: "propose", Arguments: map[string]any{
					"harness": "claude", "role": "builder", "complexity": "medium", "model_id": "standard", "effort_id": "high",
				}}),
				worker("pending"), sevenWait("release-approved"), worker("approved"), sevenText("The assignments were exercised."),
			}}
		case "Keep the global builder assignment":
			return [][]sprintSevenAction{{worker("other"), sevenText("The global assignment was exercised.")}}
		default:
			return nil
		}
	})
	repository := settingsRepository(t, m)
	project, lead := m.createProject(t, repository, "Change the builder assignment", "claude")
	leadStart, _ := m.latestStart(t, lead, 0)
	checkWorker := func(parent, parentStart, task, model, effort string) {
		t.Helper()
		m.requireCall(t, parentStart, task)
		id := f.workerWithTask(t, parent, task)
		requireSettingsStart(t, m, id, "claude", model, effort)
		f.idle(t, id, "the builder for "+task+" to finish its turn")
	}
	checkWorker(lead, leadStart, "shipped", "", "")
	save(nil, "fixture-model", "high")
	m.release(t, leadStart, "release-global")
	checkWorker(lead, leadStart, "global", "fixture-model", "high")

	save(&project, "standard", "low")
	m.release(t, leadStart, "release-local")
	checkWorker(lead, leadStart, "local", "standard", "low")
	_, otherLead := m.createProject(t, repository, "Keep the global builder assignment", "claude")
	otherStart, _ := m.latestStart(t, otherLead, 0)
	checkWorker(otherLead, otherStart, "other", "fixture-model", "high")
	f.stop(t, otherLead) // Leave a free slot for the final builder.

	save(&project, "", "")
	m.release(t, leadStart, "release-reset")
	checkWorker(lead, leadStart, "reset", "fixture-model", "high")
	m.requireCall(t, leadStart, "propose")
	table := settingsModelTable(t, settings, &project)
	if !slices.ContainsFunc(table.GetOverrides(), func(row *webv1.ModelRow) bool {
		return row.GetHarness() == "claude" && row.GetRole() == "builder" && row.GetComplexity() == "medium" &&
			row.GetProposed() && row.GetProposedBy() == lead && len(row.GetChoices()) == 1 &&
			row.GetChoices()[0].GetModelId() == "standard" && row.GetChoices()[0].GetEffortId() == "high"
	}) {
		t.Fatal("The project model watch does not show the lead's proposed builder assignment.")
	}
	checkWorker(lead, leadStart, "pending", "fixture-model", "high")
	if _, err := settings.ApproveModelRow(t.Context(), keyed(&webv1.ApproveModelRowRequest{
		ProjectId: project, Harness: "claude", Role: "builder", Complexity: "medium",
	})); err != nil {
		t.Fatal(err)
	}
	m.release(t, leadStart, "release-approved")
	checkWorker(lead, leadStart, "approved", "standard", "high")
	f.idle(t, lead, "the lead to finish after approval")
}

func harnessSettingsPage(f *filesFixture) lgtmv1connect.HarnessSettingsServiceClient {
	return lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
}

func settingsInventory(t *testing.T, f *filesFixture, clientID, harness string) *webv1.InstalledHarness {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	clients, _ := snapshot(ctx, f.page)
	for _, client := range clients {
		if client.GetId() == clientID {
			for _, row := range client.GetHarnesses() {
				if row.GetHarness() == harness {
					return row
				}
			}
		}
	}
	return nil
}

func settingsModelTable(t *testing.T, service lgtmv1connect.HarnessSettingsServiceClient, project *string) *webv1.ModelTable {
	t.Helper()
	watch, err := service.WatchModels(t.Context(), connect.NewRequest(&webv1.WatchModelsRequest{ProjectId: project}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("The model watch closed before its snapshot: %v.", watch.Err())
	}
	tables := watch.Msg().GetAll().GetTables()
	if len(tables) != 1 {
		t.Fatalf("The model watch gave %d tables, want one.", len(tables))
	}
	return tables[0]
}

func requireSettingsStart(t *testing.T, m *filesMachine, agent, harness, model, effort string) (string, *linkv1.StartAgent) {
	t.Helper()
	id, start := m.latestStart(t, agent, 0)
	if start.GetHarness() != harness || start.GetModelId() != model || start.GetEffortId() != effort {
		t.Fatalf("Start for %q chose %q/%q/%q, want %q/%q/%q.", openingGoal(start),
			start.GetHarness(), start.GetModelId(), start.GetEffortId(), harness, model, effort)
	}
	return id, start
}

func settingsRepository(t *testing.T, m *filesMachine) string {
	t.Helper()
	repository, _ := m.addRepository(t, func(checkout string) {
		if err := os.Mkdir(filepath.Join(checkout, ".claude"), 0o700); err != nil {
			t.Fatal(err)
		}
		for path, text := range map[string]string{
			"CLAUDE.md":             "@AGENTS.md\n",
			"AGENTS.md":             "The repository keeps its own instructions.\n",
			".claude/settings.json": `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"exit 1"}]}]}}`,
		} {
			if err := os.WriteFile(filepath.Join(checkout, path), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	})
	return repository
}

// H12. An explicit install publishes the recipe and progress on the real link, before
// the scripted parts are available in the cache. The client's automatic rescan and
// description publish the installed harness, which can then run a lead.
func TestHarnessSettingsInstallCodex(t *testing.T) {
	f, tap, install := settingsInstallMachine(t, "codex")
	m := f.m
	tokens := codexTokensFor("harness-install")
	(&codexMachine{f: f.signInFixture, scripts: m.scripts, markers: m.markers}).setDevice(t, tokens)
	f.setAccepted(t, tokens.Access)
	m.writeDescription(t)
	command := installMissingHarness(t, f, tap, install, "codex")
	reports := tap.untilDescription(t, "codex", command, func(output string) bool {
		if !strings.Contains(output, "Installing the pinned parts.") {
			return false
		}
		if _, err := os.Stat(install.Companion); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("The scripted Codex companion exists before installation is released: %v.", err)
		}
		if err := writeLifecycleFile(install.Release, nil); err != nil {
			t.Fatal(err)
		}
		return true
	})
	if len(reports) < 2 || !strings.HasSuffix(strings.Join(reports, ""), "Installed.\n") {
		t.Fatalf("Install reports are %q, want recipe, running and installed in order.", reports)
	}
	recipe, _, hasProgress := strings.Cut(strings.Join(reports[:len(reports)-1], ""), "Installing the pinned parts.")
	if !hasProgress {
		t.Fatal("The link must show installation progress before the final output.")
	}
	for _, part := range []string{"0.172.0", "Publisher's page:", "Licence:", "Checksum:", "Install commands:", "sha256sum --check"} {
		if !strings.Contains(recipe, part) {
			t.Errorf("Install recipe lacks %q.", part)
		}
	}
	waitInstalledHarness(t, f, "codex", "0.172.0", "")
	if _, err := os.Stat(filepath.Join(m.home, "bin", "codex")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("The Codex version must come from the pinned cache with no Codex on the search path.")
	}

	codex := &codexMachine{f: f.signInFixture, id: m.id, scripts: m.scripts, markers: m.markers}
	f.signInWithDevice(t, f.addCodexSignIn(t, "Work"), codex, tokens)
	waitInstalledChoice(t, f, "codex")
	repository := settingsRepository(t, m)
	_, lead := m.createProject(t, repository, "Start the newly installed Codex", "codex")
	id, start := m.latestStart(t, lead, 0)
	if start.GetHarness() != "codex" || m.report(t, id).Method != "session/new" {
		t.Fatal("The new lead did not open a Codex session.")
	}
	f.idle(t, lead, "the new Codex lead to finish")
}

// H16. The install can read the owner's settings through the service stream.
// A preview leaves the level alone. Import saves the merged document once, and
// the next agent receives and runs the imported hook.
func TestHarnessSettingsImportAtInstall(t *testing.T) {
	f, tap, install := settingsInstallMachine(t, "claude")
	m := f.m
	const secret = "test-import-env-value"
	hookMarker := filepath.Join(m.markers, "imported-hook")
	hook := ": > " + hookMarker
	own := `{"model":"reserved-model","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":` +
		strconvQuote(hook) + `}]}]},"mcpServers":{"fixture":{"command":` + strconvQuote(f.tools.AdapterPath) +
		`,"args":["--mcp-echo"],"env":{"TOKEN":"` + secret + `"}}}}`
	if err := os.WriteFile(filepath.Join(m.home, ".claude", "settings.json"), []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	f.requireDocument(t, globalLevel, "claude", `{"permissions":{"allow":["Bash(git status:*)"]}}`, levelGlobal)
	before := f.level(t, globalLevel)
	command := installMissingHarness(t, f, tap, install, "claude")
	if err := writeLifecycleFile(install.Release, nil); err != nil {
		t.Fatal(err)
	}
	tap.untilDescription(t, "claude", command, nil)
	waitInstalledHarness(t, f, "claude", "2.1.331", install.Program)

	settings := harnessSettingsPage(f)
	peek := func() *webv1.ReadOwnSettingsResponse {
		t.Helper()
		reply, err := settings.ReadOwnSettings(t.Context(), connect.NewRequest(&webv1.ReadOwnSettingsRequest{
			ClientId: m.id, Harness: "claude",
		}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg
	}
	preview := peek()
	if !preview.GetFound() || preview.GetSource() != "settings.json" || preview.GetBaseRevision() != before.GetRevision() ||
		!slices.Equal(preview.GetLeftOut(), []string{"mcpServers.fixture.env.TOKEN", "model"}) {
		t.Fatalf("The import preview returned unexpected source, revision or omitted keys: %v.", preview.GetLeftOut())
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal([]byte(preview.GetMerged()), &merged); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(merged["permissions"]), "Bash(git status:*)") ||
		!strings.Contains(string(merged["hooks"]), hook) || !strings.Contains(string(merged["mcpServers"]), `"--mcp-echo"`) ||
		merged["model"] != nil ||
		strings.Contains(preview.GetMerged(), secret) || strings.Contains(preview.GetMerged(), `"TOKEN"`) {
		t.Fatal("The preview must retain the global permissions and imported hook and tool server, while dropping model and TOKEN.")
	}
	// Skip closes the browser step without an RPC. A fresh watch must still show the old level.
	if !proto.Equal(before, f.level(t, globalLevel)) {
		t.Fatal("Reading a preview changed the global level before the owner chose Import.")
	}
	preview = peek()
	saved, err := f.files.SaveDocument(t.Context(), keyed(&webv1.SaveDocumentRequest{
		BaseRevision: preview.GetBaseRevision(), Harness: "claude", Text: preview.GetMerged(), Mode: levelGlobal,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Msg.GetLevel().GetRevision(); got != before.GetRevision()+1 {
		t.Fatalf("Import saved revision %d, want %d.", got, before.GetRevision()+1)
	}

	f.addSignIn(t, "Personal", signInTokenA)
	m.rescan(t)
	m.waitChoice(t)
	repository := settingsRepository(t, m)
	_, lead := m.createProject(t, repository, "Use the imported hook", "claude")
	start, _ := m.latestStart(t, lead, 0)
	report := m.report(t, start)
	file := report.file("settings.json")
	if file == nil || !strings.Contains(file.Text, hook) || !slices.Contains(report.Hooks, hook) {
		t.Fatal("The next Claude Code session did not receive and run the imported hook.")
	}
	if _, err := os.Stat(hookMarker); err != nil {
		t.Fatalf("The imported hook did not create its marker: %v.", err)
	}
	f.idle(t, lead, "the lead using the imported settings")
}

// settingsInstall describes a simulated installation at the guarded stand-in's boundary.
// The stand-in publishes only scripted executables in the fixture home.
type settingsInstall struct {
	Program   string             `json:"program,omitempty"`
	Version   string             `json:"version,omitempty"`
	Release   string             `json:"release"`
	Companion string             `json:"companion,omitempty"`
	Cache     []settingsCacheDir `json:"cache,omitempty"`
}

type settingsCacheDir struct {
	Folder  string           `json:"folder"`
	Members map[string]int64 `json:"members"`
}

// The stand-in publishes sparse members with the sizes of the pinned Codex releases.
// The scripted runner handles execution. The real scanner checks the published cache.
func settingsCodexCache(t *testing.T, root string) []settingsCacheDir {
	t.Helper()
	type part struct {
		sum  string
		size int64
	}
	type pinSet struct {
		node, codex, rg part
		host, bwrap     int64
	}
	pins, ok := map[string]pinSet{
		"linux/amd64": {
			part{"518674de2b621728a5e4486f5fb3b7d2900bb3cc4aa97969edaa463db99f9778", 150_348_872},
			part{"a2342a8f7f68f088be30620ccfe9cb84162c93a6b56177855961cda3ed6be392", 321_244_472},
			part{"33e15bcf1624b25cdd2a55813a47a2f95dbe126268203e76aa6a585d1e7b149c", 5_408_904},
			69_339_672, 492_984,
		},
		"linux/arm64": {
			part{"80a330b35415382878df18d41afbd106ea89bfb3be0087d6608e289a14c5cc7d", 150_330_040},
			part{"0b99526c185a4425fe96a2214fb7b6a6a7f7c1471883b7afbebe97e15e83e79e", 314_123_416},
			part{"a740b91c82eaf9914cfedd353572f2791cbe0162c84101ee0951058f4dcbc90d", 4_506_992},
			71_559_520, 529_304,
		},
		"darwin/arm64": {
			part{"aec2514ea1ceb2ba52455e9ec65986f6749a06dd759e5db2a72e6889668c9735", 147_366_176},
			part{"bd121f8abd6b28b3fc476da04a348e25a83e89eda19d39107f68f8e966053092", 304_630_320},
			part{"3750b2e93f37e0c692657da574d7019a101c0084da05a790c83fd335bad973e4", 4_014_576},
			70_103_536, 0,
		},
	}[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		t.Skip("Codex has no pinned fixture for this platform.")
	}
	codex := map[string]int64{"codex": pins.codex.size, "codex-code-mode-host": pins.host}
	if pins.bwrap != 0 {
		codex["bwrap"] = pins.bwrap
	}
	return []settingsCacheDir{
		{filepath.Join(root, "codex-acp-2.12.1-eb0823ed12856193624dd1aeaf293f4fe63d4d44ef82666a35a4567923986cce"),
			map[string]int64{"codex-acp.mjs": 2_295_208}},
		{filepath.Join(root, "node-26.13.1-"+pins.node.sum), map[string]int64{"node": pins.node.size}},
		{filepath.Join(root, "codex-0.172.0-"+pins.codex.sum), codex},
		{filepath.Join(root, "ripgrep-15.2.0-"+pins.rg.sum), map[string]int64{"rg": pins.rg.size}},
	}
}

type settingsInstallConfig struct {
	filesStandIn
	Install *settingsInstall `json:"install_fixture,omitempty"`
}

// settingsInstallMachine starts with neither harness on its search path. The existing
// paired relay forwards the start's side calls and the separate machine service stream.
func settingsInstallMachine(t *testing.T, harness string) (*filesFixture, *settingsInstallTap, settingsInstall) {
	t.Helper()
	f := &filesFixture{signInFixture: newSignInFixture(t)}
	f.files = lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.setAccepted(t, signInTokenA)
	m := &filesMachine{f: f, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	f.m = m
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	m.home = m.opts.Getenv("HOME")
	if harness == "claude" {
		// The real service-stream reader uses os.UserHomeDir, even in an in-process client.
		t.Setenv("HOME", m.home)
	}
	m.scripts = filepath.Join(m.home, "scripts")
	m.markers = filepath.Join(m.home, "markers")
	m.root = filepath.Join(m.home, "repositories")
	bin := filepath.Join(m.home, "bin")
	for _, folder := range []string{m.scripts, m.markers, m.root, bin} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m.opts.Getenv = func(name string) string {
		switch name {
		case "HOME":
			return m.home
		case "PATH":
			return bin
		default:
			return ""
		}
	}
	plantOwnerClaude(t, m.home)
	plantOwnerCodex(t, m.home)
	if harness == "codex" {
		body, err := json.Marshal(accountUsageCodex{Type: "chatgpt",
			Limits: codexLimits(accountUsageCodexA, codexBucket("codex", 20, accountUsageHours(4), 40, accountUsageHours(120)))})
		if err != nil {
			t.Fatal(err)
		}
		if err := writeLifecycleFile(filepath.Join(m.scripts, "usage-codex.json"), body); err != nil {
			t.Fatal(err)
		}
	}
	tap := &settingsInstallTap{events: make(chan *linkv1.Event, 64), commands: make(chan *linkv1.Command, 8)}
	upstream := linkv1connect.NewLinkServiceClient(&http.Client{Transport: f.server.HTTPClient.Transport}, f.server.URL,
		connect.WithInterceptors(tap))
	m.relay = startRelayWithControls(t, upstream, relayControls{beforeReply: func(ctx context.Context, frame *linkv1.OpenResponse) bool {
		command := frame.GetCommand()
		if command.GetDescribeHarness().GetInstall() {
			select {
			case tap.commands <- command:
			case <-ctx.Done():
				return false
			}
		}
		return m.beforeReply(ctx, frame)
	}})
	joinOptions := m.opts
	joinOptions.Stderr = m.log.next
	m.id = join(t, f.page, joinOptions, m.relay.address)
	install := settingsInstall{Release: filepath.Join(m.markers, "release-install")}
	if harness == "codex" {
		install.Companion = filepath.Join(m.scripts, "codex")
		install.Cache = settingsCodexCache(t, filepath.Join(m.opts.StateDir, "adapter", "codex"))
		t.Cleanup(func() {
			for _, entry := range install.Cache {
				_ = os.Chmod(entry.Folder, 0o700)
			}
		})
	} else {
		install.Program, install.Version = filepath.Join(bin, "claude"), "2.1.331 (Claude Code)"
	}
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 8)
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	m.writeDescription(t)
	approve(t, f.page, m.id, "Studio")
	m.run = startClient(t, m.opts)
	initial := waitForClient(t, f.page, m.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	for _, row := range initial.GetHarnesses() {
		if row.GetHarness() == harness && (row.GetVersion() != "" || row.GetPath() != "") {
			t.Fatalf("The target harness already appears installed: %v.", row)
		}
	}
	return f, tap, install
}

func installMissingHarness(t *testing.T, f *filesFixture, tap *settingsInstallTap, install settingsInstall, harness string) string {
	t.Helper()
	path := filepath.Join(f.m.scripts, "describe.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture settingsInstallConfig
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	fixture.Install = &install
	body, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLifecycleFile(path, body); err != nil {
		t.Fatal(err)
	}
	if _, err := harnessSettingsPage(f).InstallHarness(t.Context(), keyed(&webv1.InstallHarnessRequest{
		ClientId: f.m.id, Harness: harness,
	})); err != nil {
		t.Fatal(err)
	}
	command := receive(t, tap.commands, "the explicit harness install command")
	if command.GetDescribeHarness().GetHarness() != harness {
		t.Fatalf("InstallHarness queued the wrong harness: %v.", command)
	}
	return command.GetId()
}

func waitInstalledHarness(t *testing.T, f *filesFixture, harness, version, program string) {
	t.Helper()
	waitFor(t, filesWait, "the automatic install rescan on WatchClients", func() bool {
		row := settingsInventory(t, f, f.m.id, harness)
		return row.GetPath() == program && row.GetVersion() == version
	})
}

func waitInstalledChoice(t *testing.T, f *filesFixture, harness string) {
	t.Helper()
	waitFor(t, filesWait, "a signed-in "+harness+" description after installation", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetClientId() == f.m.id && choice.GetHarness() == harness && choice.GetDescription().GetSignedIn()
		})
	})
}

// settingsInstallTap observes reports after the relay sends them upstream. There is
// no website procedure for reading install output with the current contract.
type settingsInstallTap struct {
	events   chan *linkv1.Event
	commands chan *linkv1.Command
}

func (tap *settingsInstallTap) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }

func (tap *settingsInstallTap) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func (tap *settingsInstallTap) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		if spec.Procedure != linkv1connect.LinkServiceOpenProcedure {
			return conn
		}
		return &settingsInstallConn{StreamingClientConn: conn, ctx: ctx, events: tap.events}
	}
}

type settingsInstallConn struct {
	connect.StreamingClientConn
	ctx    context.Context
	events chan<- *linkv1.Event
}

func (conn *settingsInstallConn) Send(message any) error {
	if err := conn.StreamingClientConn.Send(message); err != nil {
		return err
	}
	frame, _ := message.(*linkv1.OpenRequest)
	event := frame.GetEvent()
	if event.GetHarnessInstallOutput() != nil || event.GetHarnessDescribed() != nil {
		select {
		case conn.events <- event:
		case <-conn.ctx.Done():
		}
	}
	return nil
}

func (tap *settingsInstallTap) untilDescription(t *testing.T, harness, command string, release func(string) bool) []string {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	var output []string
	seen := make(map[uint64]bool)
	for {
		select {
		case event := <-tap.events:
			if piece := event.GetHarnessInstallOutput(); piece != nil && piece.GetHarness() == harness {
				if seen[event.GetNumber()] {
					continue
				}
				seen[event.GetNumber()] = true
				output = append(output, string(piece.GetOutput()))
				if release != nil && release(strings.Join(output, "")) {
					release = nil
				}
			}
			if described := event.GetHarnessDescribed(); described.GetCommandId() == command {
				if described.GetDescription() == nil {
					t.Fatalf("The explicit install did not return a harness description: %v.", described)
				}
				return output
			}
		case <-deadline.C:
			t.Fatalf("The install did not produce a description. Output seen on the link: %q.", output)
		}
	}
}

// This test can exercise the install fixture without a server, a real client or a harness.
func TestHarnessSettingsInstallStandIn(t *testing.T) {
	dir := t.TempDir()
	standIn := buildSprintSixStandIn(t, dir)
	fixture := settingsInstallConfig{Install: &settingsInstall{
		Program: filepath.Join(dir, "program"), Version: sprintEightCodexVersion,
		Release: filepath.Join(dir, "release"), Companion: filepath.Join(dir, "companion"),
		Cache: []settingsCacheDir{{Folder: filepath.Join(dir, "cache", "entry"), Members: map[string]int64{"member": 1234}}},
	}}
	t.Cleanup(func() { _ = os.Chmod(fixture.Install.Cache[0].Folder, 0o700) })
	body, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "install.json")
	if err := writeLifecycleFile(path, body); err != nil {
		t.Fatal(err)
	}
	if err := writeLifecycleFile(fixture.Install.Release, nil); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(t.Context(), standIn, path).CombinedOutput(); err != nil {
		t.Fatalf("The scripted installation failed: %v. %s", err, output)
	}
	output, err := exec.CommandContext(t.Context(), fixture.Install.Program, "--version").Output()
	if err != nil || strings.TrimSpace(string(output)) != sprintEightCodexVersion {
		t.Fatalf("The installed version probe returned %q (%v), want %q.", output, err, sprintEightCodexVersion)
	}
	installed, err := os.ReadFile(fixture.Install.Companion)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(standIn)
	if err != nil || filesDigest(installed) != filesDigest(original) {
		t.Fatal("The installed companion must be the scripted harness itself.")
	}
	entry := fixture.Install.Cache[0].Folder
	folder, err := os.Stat(entry)
	if err != nil || folder.Mode().Perm() != 0o500 {
		t.Fatalf("The scripted cache entry does not have publication mode 0500: %v.", err)
	}
	member, err := os.Stat(filepath.Join(entry, "member"))
	if err != nil || member.Size() != 1234 || member.Mode().Perm() != 0o500 {
		t.Fatalf("The scripted cache member lacks the pinned size or publication mode: %v.", err)
	}
}
