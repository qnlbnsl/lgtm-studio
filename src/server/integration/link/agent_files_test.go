package linktest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks H1 to H8, H13 to H15, H17 and H18 of stage 2, part 10 (docs/specs/2026-12-02-
// guardrail-files-design.md, "How part 10 is proven done"). The fixture is in
// agent_files_fixture_test.go.
//
// The checks act through the calls that the website makes; the browser spec of s2-guard-web-files
// covers the pages themselves against a scripted server. Each check builds the real runner and the
// stand-in once, which takes most of its time on a loaded host, and then runs several starts, so
// each takes longer than 20 seconds.

const (
	levelGlobal  = webv1.LevelMode_LEVEL_MODE_UNSPECIFIED
	levelAdd     = webv1.LevelMode_LEVEL_MODE_ADD
	levelReplace = webv1.LevelMode_LEVEL_MODE_REPLACE
)

// H1. The guardrail text reaches every new agent. The owner saves a global text. A new Claude Code
// lead and a new Codex worker have it in their system prompt after the role instructions, and the
// owner's .claude and .codex folders are unchanged.
func TestAgentFilesGuardrailReachesEveryAgent(t *testing.T) {
	t.Parallel()
	const goal, task = "guardrail goal", "guardrail codex task"
	const rule = "H1 global rule: every agent writes plain sentences."
	f := newFilesFixture(t, true)
	m := f.m
	claudeOwner := ownerClaudeDigest(t, m.home)
	codexOwner := folderDigest(t, filepath.Join(m.home, ".codex"))
	f.saveText(t, globalLevel, rule, levelGlobal)
	m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) != goal || start.GetResumeSessionId() != "" {
			return nil
		}
		return [][]sprintSevenAction{{
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started",
				Arguments: modelPolicyWorkerArguments("builder", task)}),
			sevenText("the lead started its worker"),
		}}
	})
	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, goal, "claude")
	leadStart, _ := m.latestStart(t, lead, 0)
	requireFollows(t, m.opening(t, leadStart).SystemPrompt, f.waitSetup(t, lead, leadStart).GetInstructions(), rule, "the Claude Code lead")

	m.requireCall(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, start := m.latestStart(t, worker, 0)
	if start.GetHarness() != "codex" {
		t.Fatalf("The worker runs on %q, want codex.", start.GetHarness())
	}
	requireFollows(t, m.opening(t, workerStart).SystemPrompt, f.waitSetup(t, worker, workerStart).GetInstructions(), rule, "the Codex worker")
	f.idle(t, worker, "the Codex worker to answer its first prompt")
	f.idle(t, lead, "the lead to finish its turn")

	if ownerClaudeDigest(t, m.home) != claudeOwner {
		t.Error("The owner's .claude folder changed.")
	}
	if folderDigest(t, filepath.Join(m.home, ".codex")) != codexOwner {
		t.Error("The owner's .codex folder changed.")
	}
}

// H2. A project adds to or replaces the global level. With "Add to global", the project's agent
// gets the global text and then the project's text, and settings.json holds the keys of both
// documents merged. With "Replace global", it holds only the project's. An agent of another project
// gets only the global level.
func TestAgentFilesProjectAddsOrReplaces(t *testing.T) {
	t.Parallel()
	const global, own = "H2 global rule.", "H2 project rule."
	f := newFilesFixture(t, false)
	m := f.m
	f.saveText(t, globalLevel, global, levelGlobal)
	f.requireDocument(t, globalLevel, "claude", `{"permissions": {"allow": ["Bash(ls:*)"]}}`, levelGlobal)
	repoA, _ := m.addRepository(t, nil)
	repoB, _ := m.addRepository(t, nil)
	projectA, leadA := m.createProject(t, repoA, "project adds goal", "claude")
	f.idle(t, leadA, "the first project's lead")
	_, leadB := m.createProject(t, repoB, "other project goal", "claude")
	startB, _ := m.latestStart(t, leadB, 0)
	f.idle(t, leadB, "the other project's lead")

	a := levelRef{project: projectA}
	f.saveText(t, a, own, levelAdd)
	f.requireDocument(t, a, "claude", `{"includeCoAuthoredBy": false}`, levelAdd)
	added := f.restartAgent(t, leadA)
	if prompt := m.opening(t, added).SystemPrompt; !strings.Contains(prompt, global+"\n\n"+own) {
		t.Error("With Add, the project's agent does not get the global text and then the project's text.")
	}
	settings := filesSettings(t, m.report(t, added))
	if settings["permissions"] == nil || settings["includeCoAuthoredBy"] != false {
		t.Errorf("With Add, settings.json holds %v, want the keys of both documents.", settings)
	}
	f.idle(t, leadA, "the project's lead after Add")

	f.saveText(t, a, own, levelReplace)
	f.requireDocument(t, a, "claude", `{"includeCoAuthoredBy": false}`, levelReplace)
	replaced := f.restartAgent(t, leadA)
	prompt := m.opening(t, replaced).SystemPrompt
	if !strings.Contains(prompt, own) || strings.Contains(prompt, global) {
		t.Error("With Replace, the project's agent does not get the project's text alone.")
	}
	settings = filesSettings(t, m.report(t, replaced))
	if settings["permissions"] != nil || settings["includeCoAuthoredBy"] != false {
		t.Errorf("With Replace, settings.json holds %v, want only the project's keys.", settings)
	}

	prompt = m.opening(t, startB).SystemPrompt
	if !strings.Contains(prompt, global) || strings.Contains(prompt, own) {
		t.Error("The agent of another project does not get only the global text.")
	}
	settings = filesSettings(t, m.report(t, startB))
	if settings["permissions"] == nil || settings["includeCoAuthoredBy"] != nil {
		t.Errorf("The agent of another project has settings.json %v, want only the global keys.", settings)
	}
	f.idle(t, leadA, "the project's lead after Replace")
}

// A project that starts from a workspace gives the workspace's text to its lead and its workers,
// after the global text. A later change of the workspace reaches a new project only, and a project
// without a workspace gets nothing from it.
func TestAgentFilesWorkspaceText(t *testing.T) {
	t.Parallel()
	const global, first, second = "Workspace global rule.", "Workspace first rule.", "Workspace second rule."
	const goal, task = "workspace goal", "workspace worker task"
	f := newFilesFixture(t, false)
	m := f.m
	f.saveText(t, globalLevel, global, levelGlobal)
	m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) != goal || start.GetResumeSessionId() != "" {
			return nil
		}
		return [][]sprintSevenAction{{
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started",
				Arguments: modelPolicyWorkerArguments("builder", task)}),
			sevenText("the lead started its worker"),
		}}
	})
	repoA, _ := m.addRepository(t, nil)
	repoB, _ := m.addRepository(t, nil)
	groups := lgtmv1connect.NewWorkspaceServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	saved, err := groups.SaveWorkspace(t.Context(), keyed(&webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{repoA, repoB}, Instructions: first}))
	if err != nil {
		t.Fatal(err)
	}
	group := saved.Msg.GetWorkspace()
	create := func(repository, goal, workspace string) (string, string) {
		t.Helper()
		var project, lead string
		waitFor(t, filesWait, "the machine to accept the project", func() bool {
			reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{RunnerId: m.id, RepositoryId: repository,
				Goal: goal, Harness: "claude", ModelId: new(accountUsageOpus), EffortId: new("medium"), WorkspaceId: workspace}))
			if connect.CodeOf(err) == connect.CodeUnavailable {
				return false
			}
			if err != nil {
				t.Fatal(err)
			}
			project, lead = reply.Msg.GetProjectId(), reply.Msg.GetLeadAgentId()
			return true
		})
		return project, lead
	}
	opening := func(agent string) string {
		t.Helper()
		start, _ := m.latestStart(t, agent, 0)
		return m.opening(t, start).SystemPrompt
	}

	project, lead := create(repoA, goal, group.GetId())
	if prompt := opening(lead); !strings.Contains(prompt, global+"\n\n"+first) {
		t.Error("The lead must get the global text and then the text of the workspace.")
	}
	worker := f.workerWithTask(t, lead, task)
	if prompt := opening(worker); !strings.Contains(prompt, global+"\n\n"+first) {
		t.Error("A worker of the project must get the text of the workspace.")
	}
	if _, err := groups.SaveWorkspace(t.Context(), keyed(&webv1.SaveWorkspaceRequest{WorkspaceId: group.GetId(), BaseRevision: 1,
		Name: "Shop", RepositoryIds: group.GetRepositoryIds(), Instructions: second})); err != nil {
		t.Fatal(err)
	}
	if level := f.level(t, levelRef{project: project}); level.GetText() != first {
		t.Error("A change of the workspace must not reach an earlier project.")
	}
	_, later := create(repoB, "later goal", group.GetId())
	if prompt := opening(later); !strings.Contains(prompt, second) || strings.Contains(prompt, first) {
		t.Error("A later project must get the changed text.")
	}
	plain, without := create(repoB, "plain goal", "")
	if prompt := opening(without); strings.Contains(prompt, second) || f.level(t, levelRef{project: plain}).GetRevision() != 0 {
		t.Error("A project without a workspace must not change.")
	}
	for _, agent := range []string{lead, worker, later, without} {
		f.idle(t, agent, "the agents to finish")
	}
}

// filesSettings reads settings.json of a reported harness folder.
func filesSettings(t *testing.T, report filesReport) map[string]any {
	t.Helper()
	file := report.file("settings.json")
	if file == nil {
		t.Fatal("The agent's harness folder holds no settings.json.")
	}
	var settings map[string]any
	if json.Unmarshal([]byte(file.Text), &settings) != nil {
		t.Fatal("The agent's settings.json is not a JSON object.")
	}
	return settings
}

// H3. Settings and tool servers reach the harness. A hook and a permission rule of the Claude Code
// settings are in the agent's settings.json. A tool server of its mcpServers is in session/new
// beside lgtm, and the start report is clean. A tool server of the Codex configuration is in the
// agent's config.toml, which also holds cli_auth_credentials_store. A document with model is
// refused, and the refusal names model.
func TestAgentFilesSettingsReachTheHarness(t *testing.T) {
	t.Parallel()
	f := newFilesFixture(t, true)
	m := f.m
	hookMarker := filepath.Join(m.markers, "h3-global-hook")
	hook := ": > " + hookMarker
	claude, err := json.Marshal(map[string]any{
		"hooks":       map[string]any{"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": hook}}}}},
		"permissions": map[string]any{"allow": []string{"Bash(git status:*)"}},
		"mcpServers":  map[string]any{"docs": map[string]any{"command": f.tools.AdapterPath, "args": []string{"--mcp-echo"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.requireDocument(t, globalLevel, "claude", string(claude), levelGlobal)
	codexDocument := "[mcp_servers.docs]\ncommand = " + strconvQuote(f.tools.AdapterPath) + "\nargs = [\"--mcp-echo\"]\n"
	f.requireDocument(t, globalLevel, "codex", codexDocument, levelGlobal)

	for harness, document := range map[string]string{"claude": `{"model": "fixture-model"}`, "codex": "model = \"fixture-model\"\n"} {
		err := f.saveDocument(t, globalLevel, harness, document, levelGlobal)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "model") {
			t.Errorf("A %s document with model was answered %v, want invalid_argument naming model.", harness, err)
		}
	}

	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, "settings goal", "claude")
	leadStart, _ := m.latestStart(t, lead, 0)
	report := m.report(t, leadStart)
	settings := filesSettings(t, report)
	var hooks struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"SessionStart"`
		} `json:"hooks"`
	}
	_ = json.Unmarshal([]byte(report.file("settings.json").Text), &hooks)
	hasHook := len(hooks.Hooks.SessionStart) == 1 && len(hooks.Hooks.SessionStart[0].Hooks) == 1 &&
		hooks.Hooks.SessionStart[0].Hooks[0].Command == hook
	if !hasHook || settings["permissions"] == nil || settings["mcpServers"] != nil {
		t.Errorf("The agent's settings.json holds %v, want the hook and the permission rule without the tool servers.", settings)
	}
	if file := report.file("mcp.json"); file == nil || !strings.Contains(file.Text, `"docs"`) {
		t.Error("The agent's mcp.json does not hold the tool server docs.")
	}
	if servers := m.opening(t, leadStart).Servers; !slices.Equal(servers, []string{"docs", "lgtm"}) {
		t.Errorf("session/new names the tool servers %v, want docs and lgtm.", servers)
	}
	if !slices.Equal(report.SettingSources, []string{"user"}) {
		t.Errorf("The session reads the setting sources %v, want only user.", report.SettingSources)
	}
	if _, err := os.Stat(hookMarker); err != nil || !slices.Contains(report.Hooks, hook) {
		t.Error("The hook of the global Claude Code settings did not run when the session began.")
	}
	f.idle(t, lead, "the lead after a clean start report")

	codexRepository, _ := m.addRepository(t, nil)
	_, codexLead := m.createProject(t, codexRepository, "codex settings goal", "codex")
	codexStart, _ := m.latestStart(t, codexLead, 0)
	config := m.report(t, codexStart).file("config.toml")
	if config == nil || !strings.Contains(config.Text, "[mcp_servers.docs]") ||
		!strings.Contains(config.Text, `cli_auth_credentials_store = "file"`) {
		t.Error("The Codex agent's config.toml does not hold the tool server docs and cli_auth_credentials_store.")
	}
	f.idle(t, codexLead, "the Codex lead")
}

// strconvQuote writes a TOML basic string.
func strconvQuote(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// H4. Skills reach both harnesses. A global skill and a project's skill of the same name are saved.
// The project's agent has only the project's version under skills, and the start report is clean.
// An agent of another project, on Codex, has the global version. A removed skill is gone from the
// next start's folder.
func TestAgentFilesSkillsReachBothHarnesses(t *testing.T) {
	t.Parallel()
	const globalBody, projectBody = "The global version of the skill.", "The project's version of the skill."
	f := newFilesFixture(t, true)
	m := f.m
	f.requireSkill(t, globalLevel, "shared", skillText("shared", globalBody))
	repoA, _ := m.addRepository(t, nil)
	projectA, leadA := m.createProject(t, repoA, "skills goal", "claude")
	f.idle(t, leadA, "the project's lead")
	a := levelRef{project: projectA}
	f.requireSkill(t, a, "shared", skillText("shared", projectBody))
	started := f.restartAgent(t, leadA)
	report := m.report(t, started)
	if paths := report.under("skills/"); !slices.Equal(paths, []string{"skills/shared/SKILL.md"}) {
		t.Errorf("The project's agent has the skill files %v, want only skills/shared/SKILL.md.", paths)
	}
	if file := report.file("skills/shared/SKILL.md"); file == nil || !strings.Contains(file.Text, projectBody) {
		t.Error("The project's agent does not have the project's version of the skill.")
	}
	f.idle(t, leadA, "the project's lead with the skill, after a clean start report")

	repoB, _ := m.addRepository(t, nil)
	_, codexLead := m.createProject(t, repoB, "codex skills goal", "codex")
	codexStart, _ := m.latestStart(t, codexLead, 0)
	if file := m.report(t, codexStart).file("skills/shared/SKILL.md"); file == nil || !strings.Contains(file.Text, globalBody) {
		t.Error("The Codex agent of another project does not have the global version of the skill.")
	}
	f.idle(t, codexLead, "the Codex lead")

	f.removeSkill(t, a, "shared")
	f.removeSkill(t, globalLevel, "shared")
	removed := f.restartAgent(t, leadA)
	if paths := m.report(t, removed).under("skills/"); len(paths) != 0 {
		t.Errorf("The next start after the removal has the skill files %v, want none.", paths)
	}
	f.idle(t, leadA, "the project's lead after the removal")
}

// H5. The first start and restarts use the current instructions without
// loading checkout settings, running hooks, or asking the owner for a decision.
func TestAgentFilesRepositoryFileAutomaticImport(t *testing.T) {
	t.Parallel()
	const global = "H5 global rule."
	const agents = "H5 repository rule from AGENTS.md."
	const changed = "H5 repository rule, changed."
	f := newFilesFixture(t, false)
	m := f.m
	hookMarker := filepath.Join(m.markers, "h5-repository-hook")
	f.saveText(t, globalLevel, global, levelGlobal)
	repository, _ := m.addRepository(t, func(checkout string) {
		hook := `{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": ": > ` + hookMarker + `"}]}]}}`
		if os.WriteFile(filepath.Join(checkout, "CLAUDE.md"), []byte("@AGENTS.md\n"), 0o600) != nil ||
			os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("@rules.md\n"), 0o600) != nil ||
			os.WriteFile(filepath.Join(checkout, "rules.md"), []byte(agents+"\n"), 0o600) != nil ||
			os.MkdirAll(filepath.Join(checkout, ".claude"), 0o700) != nil ||
			os.WriteFile(filepath.Join(checkout, ".claude", "settings.json"), []byte(hook), 0o600) != nil {
			t.Fatal("Could not write the repository's files.")
		}
	})
	_, lead := m.createProject(t, repository, "repository file goal", "claude")
	first, _ := m.latestStart(t, lead, 0)
	opening := m.opening(t, first)
	if strings.Count(opening.SystemPrompt, agents) != 1 {
		t.Fatal("The first start must include the expanded repository instructions exactly once.")
	}
	guardrailAt, fileAt := strings.Index(opening.SystemPrompt, global), strings.Index(opening.SystemPrompt, agents)
	if guardrailAt < 0 || fileAt < guardrailAt {
		t.Error("On first start, the agent does not get the text of AGENTS.md after the guardrail text.")
	}
	file := f.waitRepositoryFile(t, lead, first)
	if file.GetName() != "AGENTS.md" || !file.GetGiven() || file.GetSize() != uint64(len(agents)+1) {
		t.Errorf("The approved start's Setup names %v, want AGENTS.md given with the size of its text.", file)
	}
	report := m.report(t, first)
	if !slices.Equal(report.SettingSources, []string{"user"}) || len(report.Hooks) != 0 {
		t.Errorf("The session read the sources %v and ran the hooks %v, want user and none.", report.SettingSources, report.Hooks)
	}
	if _, err := os.Stat(hookMarker); err == nil {
		t.Error("The repository's hook ran.")
	}
	f.idle(t, lead, "the start with the approved repository file")

	if os.WriteFile(filepath.Join(opening.CWD, "rules.md"), []byte(changed+"\n"), 0o600) != nil {
		t.Fatal("Could not change rules.md.")
	}
	changedStart := f.restartAgent(t, lead)
	prompt := m.opening(t, changedStart).SystemPrompt
	if strings.Count(prompt, changed) != 1 || strings.Contains(prompt, agents) {
		t.Error("The next start must use only the updated repository rules.")
	}
	f.idle(t, lead, "the start with the changed repository file")
	if !f.waitRepositoryFile(t, lead, changedStart).GetGiven() || len(f.approvals(t, repository)) != 0 {
		t.Fatal("An automatic import must leave no approval requests.")
	}

	if os.WriteFile(filepath.Join(opening.CWD, "AGENTS.md"), []byte(strings.Repeat("A long rule.\n", 3000)), 0o600) != nil {
		t.Fatal("Could not write a large AGENTS.md.")
	}
	large := f.restartAgent(t, lead)
	m.report(t, large)
	file = f.waitRepositoryFile(t, lead, large)
	if file.GetName() != "AGENTS.md" || file.GetGiven() || file.GetSize() <= 32768 {
		t.Errorf("The Setup of a start with a large AGENTS.md names %v, want it not given with its size.", file)
	}
	f.idle(t, lead, "the start with the large repository file")
}

// H6. A change waits for the next start. While a lead runs, the owner changes the global text. The
// lead's harness folder is unchanged, and its Setup shows "Changed since this start". After "Stop
// agent" and "Resume", the lead has the new text, and the mark is gone.
func TestAgentFilesChangeWaitsForTheNextStart(t *testing.T) {
	t.Parallel()
	const before, after = "H6 rule before the change.", "H6 rule after the change."
	f := newFilesFixture(t, false)
	m := f.m
	f.saveText(t, globalLevel, before, levelGlobal)
	f.requireSkill(t, globalLevel, "kept", skillText("kept", "Before the change."))
	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, "change goal", "claude")
	first, _ := m.latestStart(t, lead, 0)
	m.report(t, first)
	f.idle(t, lead, "the lead")
	if f.waitSetup(t, lead, first).GetChangedSince() {
		t.Error("The Setup shows a change before any change.")
	}
	folder := m.ownedDigest(t, lead)

	f.saveText(t, globalLevel, after, levelGlobal)
	f.requireSkill(t, globalLevel, "kept", skillText("kept", "After the change."))
	waitFor(t, filesWait, "Changed since this start", func() bool { return f.setup(t, lead).GetChangedSince() })
	if m.ownedDigest(t, lead) != folder {
		t.Error("The running lead's harness folder changed.")
	}
	if m.startsOf(lead) != 1 {
		t.Error("The change started the running lead again.")
	}

	resumed := f.restartAgent(t, lead)
	if prompt := m.opening(t, resumed).SystemPrompt; !strings.Contains(prompt, after) || strings.Contains(prompt, before) {
		t.Error("The resumed lead does not have the new text.")
	}
	if file := m.report(t, resumed).file("skills/kept/SKILL.md"); file == nil || !strings.Contains(file.Text, "After the change.") {
		t.Error("The resumed lead does not have the new files.")
	}
	if f.waitSetup(t, lead, resumed).GetChangedSince() {
		t.Error("The mark stayed after the resume.")
	}
	f.idle(t, lead, "the resumed lead")
}

// H7. Setup shows what a start received. The instructions and each file in Setup equal, byte for
// byte, what the stand-in received. A start whose files the server cannot serve fails with
// "instructions missing".
func TestAgentFilesSetupShowsWhatTheStartReceived(t *testing.T) {
	t.Parallel()
	const rule = "H7 global rule."
	const unserved = "unserved files goal"
	f := newFilesFixture(t, false)
	m := f.m
	f.saveText(t, globalLevel, rule, levelGlobal)
	f.requireDocument(t, globalLevel, "claude",
		`{"permissions": {"allow": ["Bash(ls:*)"]}, "mcpServers": {"docs": {"command": "`+f.tools.AdapterPath+`", "args": ["--mcp-echo"]}}}`, levelGlobal)
	f.requireSkill(t, globalLevel, "shown", skillText("shown", "A skill that Setup shows."),
		&webv1.SkillFile{Path: "references/notes.md", Content: []byte("Notes of the skill.\n")})
	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, "setup goal", "claude")
	start, command := m.latestStart(t, lead, 0)
	opening, report := m.opening(t, start), m.report(t, start)
	f.idle(t, lead, "the lead")
	setup := f.waitSetup(t, lead, start)
	if !setup.GetFilesApplied() || setup.GetMachineId() != m.id || !slices.Equal(setup.GetFilesSha256(), command.GetFilesSha256()) {
		t.Error("Setup did not confirm the managed files installed for this start on the selected machine.")
	}
	if opening.SystemPrompt != setup.GetInstructions() {
		t.Error("The instructions in Setup differ from the system prompt that the stand-in received.")
	}
	if !strings.Contains(setup.GetInstructions(), rule) {
		t.Error("The instructions in Setup do not hold the guardrail text.")
	}
	var shown []string
	for _, file := range setup.GetFiles() {
		shown = append(shown, file.GetPath())
		seen := report.file(file.GetPath())
		if seen == nil || seen.Text != file.GetText() {
			t.Errorf("The file %s in Setup differs from the file in the agent's harness folder.", file.GetPath())
		}
	}
	slices.Sort(shown)
	if want := []string{"mcp.json", "settings.json", "skills/shown/SKILL.md", "skills/shown/references/notes.md"}; !slices.Equal(shown, want) {
		t.Errorf("Setup shows the files %v, want %v.", shown, want)
	}
	if !slices.ContainsFunc(setup.GetFixed(), func(file *webv1.StartFile) bool { return file.GetText() != "" }) {
		t.Error("Setup does not show LGTM Studio's own keys.")
	}
	// The server loses the record of the start's files before the runner asks for them.
	observer := openObserver(t, f.server)
	var observerMu sync.Mutex
	m.mu.Lock()
	m.onStart = func(_ string, start *linkv1.StartAgent) {
		if openingGoal(start) != unserved {
			return
		}
		observerMu.Lock()
		defer observerMu.Unlock()
		if _, err := observer.Exec(context.Background(), "DELETE FROM link_start_files WHERE agent_id = $1", start.GetAgentId()); err != nil {
			panic("the fixture could not remove the record of the start's files")
		}
	}
	m.mu.Unlock()
	other, _ := m.addRepository(t, nil)
	_, failing := m.createProject(t, other, unserved, "claude")
	failed := f.log.wait(t, filesWait, "the start without its files to fail", failing, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED
	})
	if reason := failed.GetFailure().GetReason(); reason != webv1.AgentFailureReason_AGENT_FAILURE_REASON_INSTRUCTIONS_MISSING {
		t.Errorf("The start whose files the server cannot serve failed with %s, want instructions missing.", reason)
	}
	if f.setup(t, failing).GetFilesApplied() {
		t.Error("Setup confirmed delivery for a start that never received its files.")
	}
}

// H8. The owner edits a role. The owner saves a builder's text, and the builder of the next project
// gets it. After "Restore shipped text", a builder of the open run keeps the owner's text, and the
// builder of the next project gets the shipped text.
func TestAgentFilesOwnerEditsARole(t *testing.T) {
	t.Parallel()
	const goal, laterGoal = "role text goal", "later role text goal"
	const custom = "H8 builder text of the owner."
	f := newFilesFixture(t, false)
	m := f.m
	shipped := f.roleText(t, webv1.AgentRole_AGENT_ROLE_BUILDER).GetShippedText()
	if strings.TrimSpace(shipped) == "" {
		t.Fatal("The builder has no shipped text.")
	}
	if _, err := f.files.SaveRoleText(t.Context(), keyed(&webv1.SaveRoleTextRequest{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Text: new(custom)})); err != nil {
		t.Fatalf("SaveRoleText failed (%s: %v).", connect.CodeOf(err), err)
	}
	m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if start.GetResumeSessionId() != "" {
			return nil
		}
		if openingGoal(start) == laterGoal {
			return [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "shipped", Arguments: modelPolicyWorkerArguments("builder", "task with the shipped text")}),
				sevenText("the lead started its builder"),
			}}
		}
		if openingGoal(start) != goal {
			return nil
		}
		return [][]sprintSevenAction{{
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "custom", Arguments: modelPolicyWorkerArguments("builder", "task with the owner's text")}),
			sevenWait("restored"),
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "kept", Arguments: modelPolicyWorkerArguments("builder", "task after the restore")}),
			sevenText("the lead started its builders"),
		}}
	})
	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, goal, "claude")
	leadStart, _ := m.latestStart(t, lead, 0)
	m.requireCall(t, leadStart, "custom")
	first := f.workerWithTask(t, lead, "task with the owner's text")
	firstStart, _ := m.latestStart(t, first, 0)
	if prompt := m.opening(t, firstStart).SystemPrompt; !strings.Contains(prompt, custom) || strings.Contains(prompt, shipped) {
		t.Error("The builder after the owner's save does not get the owner's text instead of the shipped text.")
	}

	if _, err := f.files.SaveRoleText(t.Context(), keyed(&webv1.SaveRoleTextRequest{Role: webv1.AgentRole_AGENT_ROLE_BUILDER})); err != nil {
		t.Fatalf("Restoring the shipped text failed (%s: %v).", connect.CodeOf(err), err)
	}
	m.release(t, leadStart, "restored")
	m.requireCall(t, leadStart, "kept")
	kept := f.workerWithTask(t, lead, "task after the restore")
	keptStart, _ := m.latestStart(t, kept, 0)
	if prompt := m.opening(t, keptStart).SystemPrompt; !strings.Contains(prompt, custom) {
		t.Error("The open run does not keep the owner's text after Restore shipped text.")
	}
	_, laterLead := m.createProject(t, repository, laterGoal, "claude")
	laterStart, _ := m.latestStart(t, laterLead, 0)
	m.requireCall(t, laterStart, "shipped")
	second := f.workerWithTask(t, laterLead, "task with the shipped text")
	secondStart, _ := m.latestStart(t, second, 0)
	if prompt := m.opening(t, secondStart).SystemPrompt; !strings.Contains(prompt, shipped) || strings.Contains(prompt, custom) {
		t.Error("The builder after Restore shipped text does not get the shipped text.")
	}
	f.idle(t, lead, "the lead")
}

// roleText reads the text of a role as a new watch shows it.
func (f *filesFixture) roleText(t *testing.T, role webv1.AgentRole) *webv1.RoleText {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := f.files.WatchRoleTexts(ctx, connect.NewRequest(&webv1.WatchRoleTextsRequest{}))
	if err != nil {
		t.Fatalf("WatchRoleTexts failed (%s: %v).", connect.CodeOf(err), err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Could not read the watch of role texts: %v.", watch.Err())
	}
	for _, text := range watch.Msg().GetAll().GetRoles() {
		if text.GetRole() == role {
			return text
		}
	}
	t.Fatalf("The watch of role texts holds no text of %s.", role)
	return nil
}

// H13. The repository's level. A repository's text with "Add" reaches every project of that
// repository after the global text and before the project's text. A repository's Codex document
// with "Replace" is used alone under a project with "Add". A project of another repository gets
// neither. The page shows LGTM Studio's keys of each harness read-only, and the shipped global
// Antigravity document is an empty settings object: Antigravity's telemetry is off by its launch
// flag, not by a settings key (rule 6 of the Antigravity design of 2026-12-03).
//
// The Cursor composition is covered by TestCursorLaunchMergesTheComposedAgentFiles and
// TestCursorLaunchReceivesTheApprovedRepositoryInstructions in the runner agent supervisor tests.
// TestAgentFilesCursorLeadIsRefused checks the paired server's Models refusal. The
// Antigravity half is not here: no stand-in plays Antigravity in this check. The Gemini half left
// with the Gemini CLI: the Antigravity CLI build of 2026-12-03 replaced its entries and checks.
func TestAgentFilesRepositoryLevel(t *testing.T) {
	t.Parallel()
	const global, repoText, own = "H13 global rule.", "H13 repository rule.", "H13 project rule."
	f := newFilesFixture(t, true)
	m := f.m
	f.saveText(t, globalLevel, global, levelGlobal)
	f.requireDocument(t, globalLevel, "codex", "hide_agent_reasoning = true\n", levelGlobal)
	repoA, _ := m.addRepository(t, nil)
	repoB, _ := m.addRepository(t, nil)
	r := levelRef{repository: repoA}
	f.saveText(t, r, repoText, levelAdd)
	f.requireDocument(t, r, "codex", "file_opener = \"none\"\n", levelReplace)

	projectA, leadA := m.createProject(t, repoA, "repository level goal", "claude")
	f.idle(t, leadA, "the project's lead")
	f.saveText(t, levelRef{project: projectA}, own, levelAdd)
	started := f.restartAgent(t, leadA)
	if prompt := m.opening(t, started).SystemPrompt; !strings.Contains(prompt, global+"\n\n"+repoText+"\n\n"+own) {
		t.Error("The project's agent does not get the global text, the repository's text and the project's text in order.")
	}
	f.idle(t, leadA, "the project's lead with three levels")

	codexProject, codexLead := m.createProject(t, repoA, "repository level codex goal", "codex")
	f.idle(t, codexLead, "the Codex lead")
	f.requireDocument(t, levelRef{project: codexProject}, "codex", "show_raw_agent_reasoning = false\n", levelAdd)
	codexStart := f.restartAgent(t, codexLead)
	config := m.report(t, codexStart).file("config.toml")
	if config == nil || !strings.Contains(config.Text, "file_opener") || !strings.Contains(config.Text, "show_raw_agent_reasoning") ||
		strings.Contains(config.Text, "hide_agent_reasoning") {
		t.Error("The Codex agent's config.toml does not hold the repository's document alone with the project's keys.")
	}
	f.idle(t, codexLead, "the Codex lead after the restart")

	_, leadB := m.createProject(t, repoB, "other repository goal", "codex")
	startB, _ := m.latestStart(t, leadB, 0)
	if prompt := m.opening(t, startB).SystemPrompt; !strings.Contains(prompt, global) || strings.Contains(prompt, repoText) || strings.Contains(prompt, own) {
		t.Error("The agent of another repository does not get only the global text.")
	}
	if config := m.report(t, startB).file("config.toml"); config == nil || !strings.Contains(config.Text, "hide_agent_reasoning") ||
		strings.Contains(config.Text, "file_opener") {
		t.Error("The Codex agent of another repository does not get only the global Codex document.")
	}
	f.idle(t, leadB, "the lead of the other repository")

	level := f.level(t, globalLevel)
	var fixed []string
	for _, document := range level.GetFixed() {
		if strings.TrimSpace(document.GetText()) != "" {
			fixed = append(fixed, document.GetHarness())
		}
	}
	slices.Sort(fixed)
	if !slices.Equal(fixed, []string{"antigravity", "claude", "codex", "cursor"}) {
		t.Errorf("The global level shows LGTM Studio's keys of %v, want all four harnesses.", fixed)
	}
	antigravity := ""
	for _, document := range level.GetDocuments() {
		if document.GetHarness() == "gemini" {
			t.Error("The global level holds a document of the retired gemini harness.")
		}
		if document.GetHarness() == "antigravity" {
			antigravity = document.GetText()
		}
	}
	var shipped map[string]any
	if json.Unmarshal([]byte(antigravity), &shipped) != nil || shipped == nil || len(shipped) != 0 {
		t.Errorf("The shipped global Antigravity document is %q, want an empty settings object.", antigravity)
	}
	runPairedBrowser(t, f.server.URL, "show the three levels of Agent files", repositoryLevelBrowserScript,
		"LGTM_AGENT_FILES_REPOSITORY="+repoA, "LGTM_AGENT_FILES_PROJECT="+projectA, "LGTM_AGENT_FILES_CODEX_PROJECT="+codexProject)
}

// H14. Skills of several files and secrets. A skill with SKILL.md, a reference and a script reaches
// the agent's folder, the script at mode 0700, and the start report is clean. The owner stores a
// secret and names it under env of a tool server. The stand-in reports the secret's value in its
// environment, and no file of its folder, no reply of the public interface, no log and no table
// holds it. Setup shows the reference. A reference outside env and headers is refused.
func TestAgentFilesSkillFilesAndSecrets(t *testing.T) {
	t.Parallel()
	const secret = "h14-secret-value-0123456789abcdefghijklmnop"
	f := newFilesFixture(t, false)
	m := f.m
	f.requireSkill(t, globalLevel, "helper", skillText("helper", "Run the helper script."),
		&webv1.SkillFile{Path: "references/guide.md", Content: []byte("The guide of the helper.\n")},
		&webv1.SkillFile{Path: "scripts/run.sh", Content: []byte("#!/bin/sh\necho helper\n"), Program: true})
	repository, _ := m.addRepository(t, nil)
	_, first := m.createProject(t, repository, "skill files goal", "claude")
	firstStart, _ := m.latestStart(t, first, 0)
	report := m.report(t, firstStart)
	for path, mode := range map[string]uint32{
		"skills/helper/SKILL.md": 0o600, "skills/helper/references/guide.md": 0o600, "skills/helper/scripts/run.sh": 0o700,
	} {
		if file := report.file(path); file == nil || file.Mode != mode {
			t.Errorf("The agent's %s is missing or has mode %o, want %o.", path, file.modeOrZero(), mode)
		}
	}
	f.idle(t, first, "the lead with the skill's files after a clean start report")

	// The secret. OpenBao holds it under agent-secrets/<name> (rule 15b).
	if _, err := f.files.SetToolSecret(t.Context(), keyed(&webv1.SetToolSecretRequest{Name: "DOCS_TOKEN", Value: secret})); err != nil {
		t.Fatalf("SetToolSecret failed (%s: %v).", connect.CodeOf(err), err)
	}
	outside := `{"mcpServers": {"docs": {"command": "` + f.tools.AdapterPath + `", "args": ["${secret:DOCS_TOKEN}"]}}}`
	if err := f.saveDocument(t, globalLevel, "claude", outside, levelGlobal); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A reference outside env and headers was answered %v, want invalid_argument.", err)
	}
	f.requireDocument(t, globalLevel, "claude",
		`{"mcpServers": {"docs": {"command": "`+f.tools.AdapterPath+`", "args": ["--mcp-echo"], "env": {"DOCS_TOKEN": "${secret:DOCS_TOKEN}"}}}}`, levelGlobal)
	other, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, other, "secrets goal", "claude")
	start, _ := m.latestStart(t, lead, 0)
	report = m.report(t, start)
	found := false
	for _, entry := range report.Environment {
		if _, value, ok := strings.Cut(entry, "="); ok && value == secret {
			found = true
		}
	}
	if !found {
		t.Error("The stand-in's environment does not hold the secret's value.")
	}
	for _, file := range report.Files {
		if strings.Contains(file.Text, secret) {
			t.Errorf("The agent's file %s holds the secret's value.", file.Path)
		}
	}
	f.idle(t, lead, "the lead after a clean start report")

	setup := f.waitSetup(t, lead, start)
	mcp, ok := setupFile(setup, "mcp.json")
	if !ok || !strings.Contains(mcp, "DOCS_TOKEN") || strings.Contains(mcp, secret) {
		t.Error("Setup does not show the reference of the secret in mcp.json.")
	}
	for what, message := range map[string]any{"the Setup": setup, "the level": f.level(t, globalLevel), "the secrets": f.toolSecrets(t)} {
		data, err := json.Marshal(message)
		if err != nil || strings.Contains(string(data), secret) {
			t.Errorf("The reply of %s holds the secret's value.", what)
		}
	}
	f.requireNoValue(t, secret, lead)
}

// modeOrZero returns the mode of a reported file, or 0 for a missing file.
func (f *fileSeen) modeOrZero() uint32 {
	if f == nil {
		return 0
	}
	return f.Mode
}

// toolSecrets reads the secrets as a new watch shows them.
func (f *filesFixture) toolSecrets(t *testing.T) []byte {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := f.files.WatchToolSecrets(ctx, connect.NewRequest(&webv1.WatchToolSecretsRequest{}))
	if err != nil {
		t.Fatalf("WatchToolSecrets failed (%s: %v).", connect.CodeOf(err), err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Could not read the watch of secrets: %v.", watch.Err())
	}
	names := watch.Msg().GetAll().GetSecrets()
	if len(names) != 1 || names[0].GetName() != "DOCS_TOKEN" {
		t.Errorf("The watch of secrets lists %v, want DOCS_TOKEN.", names)
	}
	data, err := protojson.Marshal(watch.Msg())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// H15. Large compositions. A composition of 600 KiB arrives in three pages of GetStartFiles and
// matches its hash, so the start runs. A save that would pass 1 MiB is refused.
func TestAgentFilesLargeComposition(t *testing.T) {
	t.Parallel()
	f := newFilesFixture(t, false)
	m := f.m
	part := func(skill string, index int) *webv1.SkillFile {
		return &webv1.SkillFile{Path: "parts/part-" + string(rune('a'+index)) + ".txt",
			Content: []byte(strings.Repeat(skill[len(skill)-1:], 50<<10))}
	}
	total := 0
	for _, name := range []string{"large-a", "large-b", "large-c", "large-d"} {
		files := []*webv1.SkillFile{part(name, 0), part(name, 1), part(name, 2)}
		for _, file := range files {
			total += len(file.GetContent())
		}
		f.requireSkill(t, globalLevel, name, skillText(name, "A large skill."), files...)
	}
	if total < 600<<10 {
		t.Fatalf("The composition holds %d bytes, want at least 600 KiB.", total)
	}
	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, "large goal", "claude")
	start, _ := m.latestStart(t, lead, 0)
	report := m.report(t, start)
	if paths := report.under("skills/"); len(paths) != 16 {
		t.Errorf("The agent's folder holds %d skill files, want 16.", len(paths))
	}
	f.idle(t, lead, "the lead with the large composition")
	var served []uint32
	for _, page := range m.link.pagesOf(start) {
		if page.code != 0 || page.pages != 3 {
			t.Errorf("A page of the start's files was answered %s with %d pages, want 3 pages.", page.code, page.pages)
		}
		served = append(served, page.page)
	}
	slices.Sort(served)
	if !slices.Equal(served, []uint32{0, 1, 2}) {
		t.Errorf("The runner fetched the pages %v, want 0, 1 and 2.", served)
	}

	// A skill of 248 KiB keeps the composition below 1 MiB, and a second one passes it.
	huge := func(name string) []*webv1.SkillFile {
		var files []*webv1.SkillFile
		for index := range 4 {
			files = append(files, &webv1.SkillFile{Path: "parts/huge-" + string(rune('a'+index)) + ".txt", Content: []byte(strings.Repeat("h", 62<<10))})
		}
		return files
	}
	f.requireSkill(t, globalLevel, "large-e", skillText("large-e", "A skill below the bound."), huge("large-e")...)
	if err := f.saveSkill(t, globalLevel, "large-f", skillText("large-f", "A skill past the bound."), huge("large-f")...); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("A save past 1 MiB was answered %v, want failed_precondition.", err)
	}
}

// H17. The history of a level. The owner saves the global text three times and a skill once.
// "History" lists four revisions with the parts they changed. The first and the third revision
// differ in their changed line. "Restore" of the first revision makes a fifth revision with its
// content, and a new agent gets that text. A restore from an older base revision is refused.
func TestAgentFilesLevelHistory(t *testing.T) {
	t.Parallel()
	const first = "H17 line one.\nH17 line two.\n"
	const second = "H17 line one.\nH17 line two, changed.\n"
	const third = "H17 line one.\nH17 line three.\n"
	f := newFilesFixture(t, false)
	m := f.m
	for _, text := range []string{first, second, third} {
		f.saveText(t, globalLevel, text, levelGlobal)
	}
	f.requireSkill(t, globalLevel, "noted", skillText("noted", "A skill of the history."))
	history, err := f.files.ListLevelHistory(t.Context(), connect.NewRequest(&webv1.ListLevelHistoryRequest{}))
	if err != nil {
		t.Fatalf("ListLevelHistory failed (%s: %v).", connect.CodeOf(err), err)
	}
	var listed []string
	for _, revision := range history.Msg.GetRevisions() {
		listed = append(listed, strings.Join(revision.GetChanged(), ",")+"@"+strconvUint(revision.GetRevision()))
	}
	if want := []string{"skill:noted@4", "text@3", "text@2", "text@1"}; !slices.Equal(listed, want) {
		t.Errorf("History lists %v, want %v.", listed, want)
	}
	revisionText := func(revision uint64) string {
		reply, err := f.files.GetLevelRevision(t.Context(), connect.NewRequest(&webv1.GetLevelRevisionRequest{Revision: revision}))
		if err != nil {
			t.Fatalf("GetLevelRevision %d failed (%s: %v).", revision, connect.CodeOf(err), err)
		}
		return reply.Msg.GetLevel().GetText()
	}
	one, three := strings.Split(revisionText(1), "\n"), strings.Split(revisionText(3), "\n")
	if len(one) != len(three) || one[0] != three[0] || one[1] == three[1] || !strings.Contains(three[1], "line three") {
		t.Errorf("The first and the third revision read %q and %q, want them to differ in the second line.", one, three)
	}

	restored, err := f.files.RestoreLevelRevision(t.Context(), keyed(&webv1.RestoreLevelRevisionRequest{BaseRevision: 4, Revision: 1}))
	if err != nil {
		t.Fatalf("RestoreLevelRevision failed (%s: %v).", connect.CodeOf(err), err)
	}
	if level := restored.Msg.GetLevel(); level.GetRevision() != 5 || level.GetText() != first {
		t.Errorf("The restore made revision %d with the text %q, want revision 5 with the first text.", level.GetRevision(), level.GetText())
	}
	if _, err := f.files.RestoreLevelRevision(t.Context(), keyed(&webv1.RestoreLevelRevisionRequest{BaseRevision: 3, Revision: 1})); connect.CodeOf(err) != connect.CodeAborted {
		t.Errorf("A restore from an older base revision was answered %v, want aborted.", err)
	}

	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, "history goal", "claude")
	start, _ := m.latestStart(t, lead, 0)
	if prompt := m.opening(t, start).SystemPrompt; !strings.Contains(prompt, first) || strings.Contains(prompt, "line three") {
		t.Error("A new agent after the restore does not get the first revision's text.")
	}
	f.idle(t, lead, "the lead after the restore")
}

func strconvUint(value uint64) string {
	data, _ := json.Marshal(value)
	return string(data)
}

// H18. Restart changed agents. An idle lead and a working worker run when the owner changes the
// global text, and a stopped lead does not. The page shows 2 changed agents. After "Restart changed
// agents", the idle lead starts again at once on its conversation and gets the new text. The worker
// finishes its turn first and then starts again the same way. Both threads hold the note of the
// restart, the stopped agent is not counted, and the count returns to 0.
func TestAgentFilesRestartChangedAgents(t *testing.T) {
	t.Parallel()
	const goal, task = "restart goal", "restart worker task"
	const before, after = "H18 rule before.", "H18 rule after."
	f := newFilesFixture(t, false)
	m := f.m
	f.saveText(t, globalLevel, before, levelGlobal)
	m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if start.GetResumeSessionId() != "" {
			return nil
		}
		switch {
		case openingGoal(start) == goal:
			return [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: modelPolicyWorkerArguments("builder", task)}),
				sevenText("the lead started its worker"),
			}}
		case openingGoal(start) == task:
			return [][]sprintSevenAction{{sevenMark("working"), sevenWait("release"), sevenText("the worker finished")}}
		}
		return nil
	})
	stoppedRepository, _ := m.addRepository(t, nil)
	_, stopped := m.createProject(t, stoppedRepository, "stopped goal", "claude")
	f.idle(t, stopped, "the lead that stops")
	f.stop(t, stopped)

	repository, _ := m.addRepository(t, nil)
	_, lead := m.createProject(t, repository, goal, "claude")
	leadStart, _ := m.latestStart(t, lead, 0)
	m.requireCall(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, _ := m.latestStart(t, worker, 0)
	m.waitMarker(t, workerStart, "working")
	f.idle(t, lead, "the lead to finish its turn")

	f.saveText(t, globalLevel, after, levelGlobal)
	waitFor(t, filesWait, "the page to show 2 changed agents", func() bool { return f.level(t, globalLevel).GetChangedAgents() == 2 })
	count := m.startCount()
	reply, err := f.files.RestartChangedAgents(t.Context(), keyed(&webv1.RestartChangedAgentsRequest{}))
	if err != nil {
		t.Fatalf("RestartChangedAgents failed (%s: %v).", connect.CodeOf(err), err)
	}
	if reply.Msg.GetMarked() != 2 {
		t.Errorf("RestartChangedAgents marked %d agents, want 2.", reply.Msg.GetMarked())
	}

	renewed, start := m.latestStart(t, lead, count)
	if start.GetResumeSessionId() != "files-session-"+leadStart {
		t.Errorf("The lead started again on the session %q, want its conversation.", start.GetResumeSessionId())
	}
	if prompt := m.opening(t, renewed).SystemPrompt; !strings.Contains(prompt, after) {
		t.Error("The restarted lead does not get the new text.")
	}
	f.waitNote(t, lead, "the lead's note of the restart", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SETUP_RENEWED)
	if m.startsOf(worker) != 1 {
		t.Error("The worker started again before its turn ended.")
	}

	m.release(t, workerStart, "release")
	workerRenewed, start := m.latestStart(t, worker, count)
	if start.GetResumeSessionId() != "files-session-"+workerStart {
		t.Errorf("The worker started again on the session %q, want its conversation.", start.GetResumeSessionId())
	}
	if prompt := m.opening(t, workerRenewed).SystemPrompt; !strings.Contains(prompt, after) {
		t.Error("The restarted worker does not get the new text.")
	}
	f.waitNote(t, worker, "the worker's note of the restart", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SETUP_RENEWED)
	if m.startsOf(stopped) != 1 {
		t.Error("The stopped lead started again.")
	}
	waitFor(t, filesWait, "the count of changed agents to return to 0", func() bool { return f.level(t, globalLevel).GetChangedAgents() == 0 })
}
