package linktest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/qnlbnsl/lgtm-studio/src/client/clienttest"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The fixture of the paired checks H1 to H8, H13 to H15, H17 and H18 of stage 2, part 10: guardrail
// files and harness settings (docs/specs/2026-12-02-guardrail-files-design.md, "How part 10 is
// proven done"). The real server runs against a real PostgreSQL and the server's test OpenBao. The
// machine is a real client behind a relay of its own, with the stand-in of testdata/stand-in as
// Claude Code and as Codex. Every start of the stand-in reports its harness folder with each file,
// its environment and the setting sources of its session (testdata/stand-in/agentfiles.go), and the
// journal holds the opening request with its system prompt. No check runs a real harness.
//
// The machine's home holds the owner's own .claude and .codex folders, as the design's checks plant
// them. Claude Code signs in with a sign-in of the server. A check that needs Codex signs Codex in
// with a device code, as the checks of part 6 do.

const filesWait = 45 * time.Second

// filesStandIn is the stand-in's configuration of one start of the checks of agent files.
type filesStandIn struct {
	sprintSevenConfig
	Codex      bool              `json:"codex"`
	SignIns    signInStandInPart `json:"sign_ins"`
	AgentFiles filesStandInPart  `json:"agent_files"`
}

type filesStandInPart struct {
	Report string `json:"report,omitempty"`
}

// filesReport is what the stand-in of a start reports when its session opens.
type filesReport struct {
	Method         string     `json:"method"`
	Folder         string     `json:"folder"`
	Files          []fileSeen `json:"files"`
	Environment    []string   `json:"environment"`
	SettingSources []string   `json:"setting_sources"`
	Hooks          []string   `json:"hooks"`
}

type fileSeen struct {
	Path   string `json:"path"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Text   string `json:"text"`
}

// file returns the file of the harness folder at path, or nil.
func (r filesReport) file(path string) *fileSeen {
	for index := range r.Files {
		if r.Files[index].Path == path {
			return &r.Files[index]
		}
	}
	return nil
}

// under lists the paths of the files under a folder of the harness folder, such as skills/.
func (r filesReport) under(prefix string) []string {
	var paths []string
	for _, file := range r.Files {
		if strings.HasPrefix(file.Path, prefix) {
			paths = append(paths, file.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

// variable returns the value of a variable of the reported environment.
func (r filesReport) variable(name string) (string, bool) {
	for _, entry := range r.Environment {
		if key, value, ok := strings.Cut(entry, "="); ok && key == name {
			return value, true
		}
	}
	return "", false
}

// filesOpening is what the opening request of a session carried, as the stand-in's journal holds it.
type filesOpening struct {
	Method       string
	CWD          string
	SystemPrompt string
	Servers      []string
}

// filesFixture is one server with one machine.
type filesFixture struct {
	*signInFixture
	files lgtmv1connect.AgentFilesServiceClient
	m     *filesMachine
}

// filesMachine is one real client behind its own relay, on which Claude Code and Codex are found.
type filesMachine struct {
	f       *filesFixture
	id      string
	opts    clienttest.Options
	log     *rawLog
	relay   *relay
	run     *runningClient
	link    *filesLink
	home    string
	scripts string
	markers string
	root    string

	mu       sync.Mutex
	starts   []string
	commands map[string]*linkv1.StartAgent
	sessions []string
	failed   bool
	// plan gives the turns of a start, or nil for the default answer to each prompt.
	plan func(startID string, start *linkv1.StartAgent) [][]sprintSevenAction
	// onStart runs before the client receives a start.
	onStart func(startID string, start *linkv1.StartAgent)
}

// newFilesFixture starts the server and one machine whose Claude Code is signed in with a sign-in
// of the server. With codex, Codex is signed in on the machine too.
func newFilesFixture(t *testing.T, codex bool) *filesFixture {
	t.Helper()
	f := &filesFixture{signInFixture: newSignInFixture(t)}
	f.files = lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	session := codexTokensFor("files")
	f.setAccepted(t, signInTokenA, session.Access)
	f.m = f.addFilesMachine(t, "Studio")
	f.addSignIn(t, "Personal", signInTokenA)
	f.m.rescan(t)
	f.m.waitChoice(t)
	if codex {
		work := f.addCodexSignIn(t, "Work")
		f.signInWithDevice(t, work, &codexMachine{f: f.signInFixture, id: f.m.id, scripts: f.m.scripts, markers: f.m.markers}, session)
	}
	f.server.KeepModelDefaults(t, newPairedID())
	return f
}

// addFilesMachine joins, approves and starts the machine, as the checks of Codex sign-ins do.
func (f *filesFixture) addFilesMachine(t *testing.T, name string) *filesMachine {
	t.Helper()
	m := &filesMachine{f: f, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	m.link = &filesLink{LinkServiceClient: f.server.Link()}
	m.relay = startRelayWithControls(t, m.link, relayControls{beforeReply: m.beforeReply})
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	installVersionProbe(t, &m.opts)
	m.home = m.opts.Getenv("HOME")
	m.scripts = filepath.Join(m.home, "scripts")
	m.markers = filepath.Join(m.home, "markers")
	m.root = filepath.Join(m.home, "repositories")
	for _, dir := range []string{m.root, m.scripts, m.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a folder of the machine's home.")
		}
	}
	plantOwnerClaude(t, m.home)
	plantOwnerCodex(t, m.home)
	probe := "#!/bin/sh\nprintf '%s\\n' '" + sprintEightCodexVersion + "'\n"
	standIn, err := os.ReadFile(f.tools.AdapterPath)
	if err != nil || os.WriteFile(filepath.Join(m.home, "bin", "codex"), []byte(probe), 0o700) != nil ||
		os.WriteFile(filepath.Join(m.scripts, "codex"), standIn, 0o700) != nil {
		t.Fatal("Could not install Codex on the machine.")
	}
	body, err := json.Marshal(accountUsageCodex{Type: "chatgpt",
		Limits: codexLimits(accountUsageCodexA, codexBucket("codex", 20, accountUsageHours(4), 40, accountUsageHours(120)))})
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "usage-codex.json"), body) != nil {
		t.Fatal("Could not write the account of Codex.")
	}
	(&codexMachine{f: f.signInFixture, scripts: m.scripts, markers: m.markers}).setDevice(t, codexTokensFor("unused"))
	m.writeDescription(t)
	joinOptions := m.opts
	joinOptions.Stderr = m.log.next
	m.id = join(t, f.page, joinOptions, m.relay.address)
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 8)
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	approve(t, f.page, m.id, name)
	m.run = startClient(t, m.opts)
	waitForClient(t, f.page, m.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	return m
}

// beforeReply writes the stand-in's configuration of a start before the client receives it.
func (m *filesMachine) beforeReply(_ context.Context, frame *linkv1.OpenResponse) bool {
	command := frame.GetCommand()
	start := command.GetStartAgent()
	if start == nil {
		return true
	}
	id := command.GetId()
	m.mu.Lock()
	if _, written := m.commands[id]; written {
		m.mu.Unlock()
		return true
	}
	m.starts = append(m.starts, id)
	m.commands[id] = start
	session := "files-session-" + id
	m.sessions = append(m.sessions, session)
	sessions := slices.Clone(m.sessions)
	plan, onStart := m.plan, m.onStart
	m.mu.Unlock()
	if onStart != nil {
		onStart(id, start)
	}
	small := modelPolicySession()
	config := filesStandIn{Codex: start.GetHarness() == "codex",
		SignIns:    signInStandInPart{Accept: m.f.accepted(), Report: m.marker(id, "sign-in.json"), Home: true},
		AgentFiles: filesStandInPart{Report: m.marker(id, "files.json")}}
	config.Version = small.version
	config.Journal, config.Marks = m.marker(id, "journal"), m.marker(id, "")
	config.Steering, config.Resume, config.Load = true, true, true
	config.SessionID, config.Sessions = session, sessions
	if config.Codex {
		small.modes = sprintEightCodexModes
		config.Options = small.config(small.modes[0].id, "gpt-6.1-sol", "medium", small.efforts)
	} else {
		model := start.GetModelId()
		if model == "" {
			model = small.models[0].id
		}
		config.Options = small.config(small.modes[0].id, model, small.efforts[0].id, small.efforts)
	}
	if plan != nil {
		config.Turns = plan(id, start)
	}
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, id+".json"), body) != nil {
		m.mu.Lock()
		m.failed = true
		m.mu.Unlock()
	}
	return true
}

// setPlan sets the turns of the machine's next starts.
func (m *filesMachine) setPlan(plan func(startID string, start *linkv1.StartAgent) [][]sprintSevenAction) {
	m.mu.Lock()
	m.plan = plan
	m.mu.Unlock()
}

// writeDescription writes the configuration of the machine's descriptions, which offers the modes
// of both harnesses and accepts the sign-ins that every stand-in accepts now.
func (m *filesMachine) writeDescription(t *testing.T) {
	t.Helper()
	small := modelPolicySession()
	small.modes = append(slices.Clone(small.modes), sprintEightCodexModes...)
	config := filesStandIn{SignIns: signInStandInPart{Accept: m.f.accepted()}}
	config.Version, config.SessionID = small.version, "files-describe"
	config.Steering, config.Resume, config.Load = true, true, true
	config.Options = small.config(small.modes[0].id, small.models[0].id, small.efforts[0].id, small.efforts)
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
}

// rescan describes the machine's harnesses again.
func (m *filesMachine) rescan(t *testing.T) {
	t.Helper()
	m.writeDescription(t)
	if _, err := m.f.page.ScanClientHarnesses(t.Context(), keyed(&webv1.ScanClientHarnessesRequest{Id: m.id})); err != nil {
		t.Fatalf("The harness rescan failed (%s).", connect.CodeOf(err))
	}
}

// waitChoice waits until the machine's Claude Code is signed in.
func (m *filesMachine) waitChoice(t *testing.T) {
	t.Helper()
	waitFor(t, filesWait, "the machine's description of Claude Code with a sign-in", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := m.f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetClientId() == m.id && choice.GetHarness() == "claude" && choice.GetSignInId() != "" && choice.Result != nil &&
				choice.GetDescription().GetSignedIn()
		})
	})
}

func (m *filesMachine) marker(startID, name string) string {
	return filepath.Join(m.markers, startID+"-"+name)
}

// waitMarker waits until the stand-in of a start wrote a marker file.
func (m *filesMachine) waitMarker(t *testing.T, startID, name string) {
	t.Helper()
	waitFor(t, filesWait, "the stand-in to write "+name, func() bool {
		m.mu.Lock()
		failed := m.failed
		m.mu.Unlock()
		if failed {
			t.Fatal("The fixture could not write a start's configuration.")
		}
		_, err := os.Stat(m.marker(startID, name))
		return err == nil
	})
}

func (m *filesMachine) release(t *testing.T, startID, name string) {
	t.Helper()
	if writeLifecycleFile(m.marker(startID, name), nil) != nil {
		t.Fatal("Could not release the stand-in.")
	}
}

// report reads what the stand-in of a start received when its session opened.
func (m *filesMachine) report(t *testing.T, startID string) filesReport {
	t.Helper()
	m.waitMarker(t, startID, "files.json")
	var report filesReport
	data, err := os.ReadFile(m.marker(startID, "files.json"))
	if err != nil || json.Unmarshal(data, &report) != nil {
		t.Fatal("Could not read what the stand-in received.")
	}
	return report
}

// opening reads the opening request of a start's session from the stand-in's journal.
func (m *filesMachine) opening(t *testing.T, startID string) filesOpening {
	t.Helper()
	m.report(t, startID)
	for _, frame := range readSprintSixJournal(t, m.marker(startID, "journal")) {
		if frame.Method != "session/new" && frame.Method != "session/resume" && frame.Method != "session/load" {
			continue
		}
		var params struct {
			CWD  string `json:"cwd"`
			Meta struct {
				SystemPrompt struct {
					Append string `json:"append"`
				} `json:"systemPrompt"`
			} `json:"_meta"`
			SystemPrompt struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"systemPrompt"`
			Servers []struct {
				Name string `json:"name"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(frame.Params, &params) != nil {
			t.Fatal("The opening request of the session is not an object.")
		}
		opening := filesOpening{Method: frame.Method, CWD: params.CWD, SystemPrompt: params.Meta.SystemPrompt.Append}
		for _, block := range params.SystemPrompt.Content {
			opening.SystemPrompt += block.Text
		}
		for _, server := range params.Servers {
			opening.Servers = append(opening.Servers, server.Name)
		}
		slices.Sort(opening.Servers)
		return opening
	}
	t.Fatal("The stand-in's journal holds no opening request.")
	return filesOpening{}
}

// latestStart returns the newest start of an agent that the machine received after the given count
// of the machine's starts.
func (m *filesMachine) latestStart(t *testing.T, agentID string, after int) (string, *linkv1.StartAgent) {
	t.Helper()
	var id string
	var start *linkv1.StartAgent
	waitFor(t, filesWait, "a start of the agent on the machine", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, candidate := range m.starts[min(after, len(m.starts)):] {
			if m.commands[candidate].GetAgentId() == agentID {
				id, start = candidate, m.commands[candidate]
			}
		}
		return start != nil
	})
	return id, start
}

// startCount is the number of starts that the machine received so far.
func (m *filesMachine) startCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.starts)
}

// startsOf counts the starts of an agent that the machine received.
func (m *filesMachine) startsOf(agentID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, id := range m.starts {
		if m.commands[id].GetAgentId() == agentID {
			count++
		}
	}
	return count
}

// agentHome is the agent's own harness folder in the client's state folder.
func (m *filesMachine) agentHome(agentID string) string {
	return filepath.Join(m.opts.StateDir, "harness-homes", agentID)
}

// ownedDigest is a digest of the paths that the client owns in an agent's Claude Code folder, with
// their names, modes and contents (rule 25).
func (m *filesMachine) ownedDigest(t *testing.T, agentID string) string {
	t.Helper()
	home := m.agentHome(agentID)
	hash := sha256.New()
	for _, name := range []string{"settings.json", "mcp.json", "config.toml"} {
		data, err := os.ReadFile(filepath.Join(home, name))
		hash.Write([]byte(name + "\x00"))
		if err == nil {
			hash.Write(data)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "skills")); err == nil {
		hash.Write([]byte(folderDigest(t, filepath.Join(home, "skills"))))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// addRepository adds a new Git checkout of the machine as a repository. Before it is added, write
// may put files into the checkout, which are committed. It returns the repository and the checkout.
func (m *filesMachine) addRepository(t *testing.T, write func(checkout string)) (string, string) {
	t.Helper()
	checkout, _, _ := gitCheckout(t)
	if write != nil {
		write(checkout)
		sprintSevenGit(t, checkout, "add", "-A")
		sprintSevenGit(t, checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Files of the agent")
	}
	reply := requireAddReply(t, addFolder(t.Context(), m.f.projects, m.id, newPairedID(), checkout), m.id, checkout)
	return reply.GetRepository().GetId(), checkout
}

// createProject creates a project on a repository with a lead of the harness, and returns the
// project and its lead.
func (m *filesMachine) createProject(t *testing.T, repositoryID, goal, harness string) (string, string) {
	t.Helper()
	model := accountUsageOpus
	if harness == "codex" {
		model = "gpt-6.1-sol"
	}
	var project, lead string
	waitFor(t, filesWait, "the machine to accept the project", func() bool {
		reply, err := m.f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
			ClientId: m.id, RepositoryId: repositoryID, Goal: goal, Harness: harness, ModelId: &model, EffortId: new("medium")}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a lead that should start (%s: %v).", connect.CodeOf(err), err)
		}
		project, lead = reply.Msg.GetProjectId(), reply.Msg.GetLeadAgentId()
		return true
	})
	return project, lead
}

// levelRef names a level: neither identifier is the global level.
type levelRef struct {
	project    string
	repository string
}

var globalLevel = levelRef{}

func (r levelRef) ids() (*string, *string) {
	var project, repository *string
	if r.project != "" {
		project = new(r.project)
	}
	if r.repository != "" {
		repository = new(r.repository)
	}
	return project, repository
}

// level reads a level as a new watch shows it.
func (f *filesFixture) level(t *testing.T, ref levelRef) *webv1.Level {
	t.Helper()
	project, repository := ref.ids()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	watch, err := f.files.WatchLevel(ctx, connect.NewRequest(&webv1.WatchLevelRequest{ProjectId: project, RepositoryId: repository}))
	if err != nil {
		t.Fatalf("WatchLevel failed (%s: %v).", connect.CodeOf(err), err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Could not read the level's watch: %v.", watch.Err())
	}
	levels := watch.Msg().GetAll().GetLevels()
	if len(levels) != 1 {
		t.Fatalf("The level's watch holds %d levels, want 1.", len(levels))
	}
	return levels[0]
}

// saveText saves the guardrail text of a level from its current revision.
func (f *filesFixture) saveText(t *testing.T, ref levelRef, text string, mode webv1.LevelMode) *webv1.Level {
	t.Helper()
	project, repository := ref.ids()
	reply, err := f.files.SaveText(t.Context(), keyed(&webv1.SaveTextRequest{ProjectId: project, RepositoryId: repository,
		BaseRevision: f.level(t, ref).GetRevision(), Text: text, Mode: mode}))
	if err != nil {
		t.Fatalf("SaveText failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg.GetLevel()
}

// saveDocument saves a harness document of a level from its current revision, and returns the
// server's error.
func (f *filesFixture) saveDocument(t *testing.T, ref levelRef, harness, text string, mode webv1.LevelMode) error {
	t.Helper()
	project, repository := ref.ids()
	_, err := f.files.SaveDocument(t.Context(), keyed(&webv1.SaveDocumentRequest{ProjectId: project, RepositoryId: repository,
		BaseRevision: f.level(t, ref).GetRevision(), Harness: harness, Text: text, Mode: mode}))
	return err
}

func (f *filesFixture) requireDocument(t *testing.T, ref levelRef, harness, text string, mode webv1.LevelMode) {
	t.Helper()
	if err := f.saveDocument(t, ref, harness, text, mode); err != nil {
		t.Fatalf("SaveDocument of %s failed (%s: %v).", harness, connect.CodeOf(err), err)
	}
}

// saveSkill saves a skill of a level from its current revision, and returns the server's error.
func (f *filesFixture) saveSkill(t *testing.T, ref levelRef, name, text string, files ...*webv1.SkillFile) error {
	t.Helper()
	project, repository := ref.ids()
	_, err := f.files.SaveSkill(t.Context(), keyed(&webv1.SaveSkillRequest{ProjectId: project, RepositoryId: repository,
		BaseRevision: f.level(t, ref).GetRevision(), Name: name, Text: text, Files: files}))
	return err
}

func (f *filesFixture) requireSkill(t *testing.T, ref levelRef, name, text string, files ...*webv1.SkillFile) {
	t.Helper()
	if err := f.saveSkill(t, ref, name, text, files...); err != nil {
		t.Fatalf("SaveSkill of %s failed (%s: %v).", name, connect.CodeOf(err), err)
	}
}

// removeSkill removes a skill of a level from its current revision.
func (f *filesFixture) removeSkill(t *testing.T, ref levelRef, name string) {
	t.Helper()
	project, repository := ref.ids()
	if _, err := f.files.RemoveSkill(t.Context(), keyed(&webv1.RemoveSkillRequest{ProjectId: project, RepositoryId: repository,
		BaseRevision: f.level(t, ref).GetRevision(), Name: name})); err != nil {
		t.Fatalf("RemoveSkill of %s failed (%s: %v).", name, connect.CodeOf(err), err)
	}
}

// skillText is the SKILL.md of a skill, with its front matter.
func skillText(name, body string) string {
	return "---\nname: " + name + "\ndescription: The skill " + name + " of the checks.\n---\n" + body + "\n"
}

// setup reads the Setup of an agent's latest start.
func (f *filesFixture) setup(t *testing.T, agentID string) *webv1.GetAgentSetupResponse {
	t.Helper()
	reply, err := f.files.GetAgentSetup(t.Context(), connect.NewRequest(&webv1.GetAgentSetupRequest{AgentId: agentID}))
	if err != nil {
		t.Fatalf("GetAgentSetup failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg
}

// waitSetup waits until the Setup of an agent names the start and returns it.
func (f *filesFixture) waitSetup(t *testing.T, agentID, startID string) *webv1.GetAgentSetupResponse {
	t.Helper()
	var setup *webv1.GetAgentSetupResponse
	waitFor(t, filesWait, "the Setup of the agent's start", func() bool {
		reply, err := f.files.GetAgentSetup(t.Context(), connect.NewRequest(&webv1.GetAgentSetupRequest{AgentId: agentID}))
		if err != nil {
			return false
		}
		setup = reply.Msg
		return setup.GetStartId() == startID
	})
	return setup
}

// waitRepositoryFile waits until the Setup of an agent's start names its repository file, which the
// client reports after the session opened, and returns it.
func (f *filesFixture) waitRepositoryFile(t *testing.T, agentID, startID string) *webv1.RepositoryFile {
	t.Helper()
	var file *webv1.RepositoryFile
	waitFor(t, filesWait, "the Setup to name the start's repository file", func() bool {
		reply, err := f.files.GetAgentSetup(t.Context(), connect.NewRequest(&webv1.GetAgentSetupRequest{AgentId: agentID}))
		if err != nil || reply.Msg.GetStartId() != startID {
			return false
		}
		file = reply.Msg.GetRepositoryFile()
		return file != nil
	})
	return file
}

// setupFile returns the text of a file of a Setup, and whether the Setup holds it.
func setupFile(setup *webv1.GetAgentSetupResponse, path string) (string, bool) {
	for _, file := range setup.GetFiles() {
		if file.GetPath() == path {
			return file.GetText(), true
		}
	}
	return "", false
}

// approvals lists the repository file approvals of a repository.
func (f *filesFixture) approvals(t *testing.T, repositoryID string) []*webv1.RepositoryFileApproval {
	t.Helper()
	reply, err := f.files.ListRepositoryFileApprovals(t.Context(), connect.NewRequest(&webv1.ListRepositoryFileApprovalsRequest{RepositoryId: repositoryID}))
	if err != nil {
		t.Fatalf("ListRepositoryFileApprovals failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg.GetApprovals()
}

// restartAgent stops an agent and resumes it, and returns its new start.
func (f *filesFixture) restartAgent(t *testing.T, agentID string) string {
	t.Helper()
	f.stop(t, agentID)
	before := f.m.startCount()
	f.resume(t, agentID)
	startID, _ := f.m.latestStart(t, agentID, before)
	return startID
}

// requireFollows fails unless the system prompt of a start is the Setup's instructions, which end
// with the guardrail text after the role's text and a blank line.
func requireFollows(t *testing.T, prompt, setupInstructions, guardrail, what string) {
	t.Helper()
	if !strings.HasPrefix(prompt, setupInstructions) {
		t.Errorf("The system prompt of %s does not begin with the instructions that its Setup shows.", what)
	}
	index := strings.Index(prompt, "\n\n"+guardrail)
	if index <= 0 {
		t.Errorf("The system prompt of %s does not hold the guardrail text after the role's text and a blank line.", what)
	}
}

// filesDigest is the SHA-256 of a text in lowercase hexadecimal, as the stand-in reports a file.
func filesDigest(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// filesLink is the server's link as the machine's relay reaches it. It records each page of agent
// files that the server serves, without the files' contents.
type filesLink struct {
	linkv1connect.LinkServiceClient
	mu    sync.Mutex
	pages []filesPage
}

// filesPage is one answered call of GetStartFiles.
type filesPage struct {
	start string
	page  uint32
	pages uint32
	files int
	code  connect.Code
}

func (l *filesLink) GetStartFiles(ctx context.Context, call *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	reply, err := l.LinkServiceClient.GetStartFiles(ctx, call)
	record := filesPage{start: call.Msg.GetStartId(), page: call.Msg.GetPage()}
	if err != nil {
		record.code = connect.CodeOf(err)
	} else {
		record.pages, record.files = reply.Msg.GetPages(), len(reply.Msg.GetFiles())
	}
	l.mu.Lock()
	l.pages = append(l.pages, record)
	l.mu.Unlock()
	return reply, err
}

// pagesOf returns the answered calls of GetStartFiles of a start.
func (l *filesLink) pagesOf(startID string) []filesPage {
	l.mu.Lock()
	defer l.mu.Unlock()
	var pages []filesPage
	for _, page := range l.pages {
		if page.start == startID {
			pages = append(pages, page)
		}
	}
	return pages
}

// requireCall waits for the record of a tool call of a start's stand-in and fails unless the call
// succeeded.
func (m *filesMachine) requireCall(t *testing.T, startID, name string) {
	t.Helper()
	m.waitMarker(t, startID, name)
	var record sprintSevenRecord
	data, err := os.ReadFile(m.marker(startID, name))
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("Could not read the record of a tool call of the stand-in.")
	}
	requireSprintSevenGiven(t, record)
	if !record.succeeded() {
		t.Fatalf("The call %s failed: %s %s", name, record.Result, record.Error)
	}
}

// requireNoValue fails when a table of the database, a log of either program, a file of the
// client's state folder, or a thread holds any form of a secret's value.
func (f *filesFixture) requireNoValue(t *testing.T, value string, agents ...string) {
	t.Helper()
	forms := signInForms(value)
	rows, err := f.db.Query(t.Context(), `
SELECT quote_ident(table_schema) || '.' || quote_ident(table_name) FROM information_schema.tables
WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		t.Fatal("Could not list the tables of the database.")
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatal("Could not read the tables of the database.")
	}
	for _, table := range tables {
		for _, form := range forms {
			if scalar[int64](t, f.db, "SELECT count(*) FROM "+table+" t WHERE strpos(t::text, $1) > 0", form) != 0 {
				t.Errorf("The table %s holds a form of the secret's value.", table)
			}
		}
	}
	holds := func(text []byte) bool {
		return slices.ContainsFunc(forms, func(form string) bool { return bytes.Contains(text, []byte(form)) })
	}
	if holds([]byte(f.serverLog.String())) {
		t.Error("The server's log holds a form of the secret's value.")
	}
	if holds([]byte(f.m.log.String())) {
		t.Error("The client's log holds a form of the secret's value.")
	}
	_ = filepath.WalkDir(f.m.opts.StateDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil && holds(data) {
			rel, _ := filepath.Rel(f.m.opts.StateDir, path)
			t.Errorf("The client's file %s holds a form of the secret's value.", rel)
		}
		return nil
	})
	for _, agentID := range agents {
		for _, item := range f.thread(t, agentID) {
			if data, err := protojson.Marshal(item); err != nil || holds(data) {
				t.Error("A thread holds a form of the secret's value.")
			}
		}
	}
}
