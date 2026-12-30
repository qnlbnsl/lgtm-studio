package linktest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The fixture of the paired checks G1 to G6 of stage 2, part 6: the server holds every sign-in of
// Claude Code (docs/specs/2026-12-02-server-holds-every-sign-in-design.md, "How part 6 is proven
// done"). The real server runs against a real PostgreSQL and the server's test OpenBao. Each
// machine is a real runner behind a relay of its own, with the stand-in of testdata/stand-in as
// Claude Code. The stand-in reads the token and the harness folder that the runner hands it,
// accepts only the tokens that the check lists, and keeps its conversations in its harness folder
// (testdata/stand-in/signins.go). No check runs the real Claude Code.
//
// Every machine's home holds the owner's own Claude Code files, as the design's checks plant them:
// .claude/.credentials.json and a conversation under .claude/projects. No machine has a sign-in of
// its own that the stand-in accepts.

// The relay of the paired checks forwards the two calls of sign-ins beside the stream to the
// server with the runner's connection token, as it forwards the calls of sprint 7. It keeps no
// copy of either call, because each carries a secret.

func (r *relay) GetSignIn(ctx context.Context, call *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	return forwardGetSignIn(ctx, r.upstream, call)
}

func (p *sprintFiveOutputTap) GetSignIn(ctx context.Context, call *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	return forwardGetSignIn(ctx, p.upstream, call)
}

func forwardGetSignIn(ctx context.Context, upstream linkv1connect.LinkServiceClient, call *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := upstream.GetSignIn(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

func (r *relay) PutSignIn(ctx context.Context, call *connect.Request[linkv1.PutSignInRequest]) (*connect.Response[linkv1.PutSignInResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := r.upstream.PutSignIn(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

const (
	signInWait = 45 * time.Second
	// The tokens of the checks have the form of `claude setup-token`.
	signInTokenA     = "sk-ant-oat01-SignInCheckTokenA_0123456789abcdefghijklmnopqrstuv"
	signInTokenB     = "sk-ant-oat01-SignInCheckTokenB_0123456789abcdefghijklmnopqrstuv"
	signInOwnerToken = "sk-ant-oat01-OwnersOwnMachineToken_0123456789abcdefghijklmnop"
)

// signInDigest is the SHA-256 digest of a token in lowercase hexadecimal, as the stand-in reports
// it.
func signInDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

// signInForms are the forms of a secret that no record may hold, as the runner's filter makes them.
func signInForms(secret string) []string {
	raw := []byte(secret)
	return []string{secret, hex.EncodeToString(raw),
		base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw),
		base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw)}
}

// signInStandIn is the stand-in's configuration of one start with the part of the sign-in checks.
type signInStandIn struct {
	sprintSevenConfig
	SignIns signInStandInPart `json:"sign_ins"`
}

type signInStandInPart struct {
	Accept []string `json:"accept"`
	Report string   `json:"report,omitempty"`
	Home   bool     `json:"home"`
	Native bool     `json:"native,omitempty"`
}

// signInSeen is what the stand-in of a start reports.
type signInSeen struct {
	TokenSHA256 string `json:"token_sha256"`
	ConfigDir   string `json:"config_dir"`
	Accepted    bool   `json:"accepted"`
}

// signInFixture is one server with its machines.
type signInFixture struct {
	t         *testing.T
	server    *servertest.Server
	serverLog *rawLog
	page      lgtmv1connect.RunnerServiceClient
	projects  lgtmv1connect.ProjectServiceClient
	agents    lgtmv1connect.AgentServiceClient
	signIns   lgtmv1connect.SignInServiceClient
	usage     lgtmv1connect.UsageServiceClient
	db        *pgx.Conn
	log       *lifecycleAgentLog
	tools     itemSevenRunner

	bubblewrap string
	modelsOnce sync.Once
	mu         sync.Mutex
	// accept are the digests of the tokens that every stand-in accepts from now on.
	accept []string
	// plan gives the turns of a start, or nil for the default answer to each prompt.
	plan func(m *signInMachine, startID string, start *linkv1.StartAgent) [][]sprintSevenAction
}

// signInMachine is one real runner behind its own relay.
type signInMachine struct {
	f       *signInFixture
	id      string
	opts    runnertest.Options
	log     *rawLog
	relay   *relay
	run     *runningRunner
	home    string
	scripts string
	markers string
	root    string

	mu       sync.Mutex
	starts   []string
	commands map[string]*linkv1.StartAgent
	failed   bool
	native   bool
	// holdChecks, while it is open, keeps each check of a sign-in from reaching the runner.
	holdChecks chan struct{}
	// holdStarts does the same for each start of an agent, and heldStart hears of the first one.
	holdStarts, heldStart chan struct{}
}

// newSignInFixture starts the server and builds the real runner and the stand-in once.
func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()
	requirePostgres(t)
	return startSignInFixture(t, false)
}

func startSignInFixture(t *testing.T, local bool) *signInFixture {
	t.Helper()
	f := &signInFixture{t: t, serverLog: &rawLog{next: new(diagnostics)}}
	f.server = startPairedServer(t, servertest.Options{Password: fixturePassword, Log: f.serverLog, Local: local})
	f.page = f.server.Clients(t)
	f.projects = projectService(f.server)
	httpClient := copyProjectHTTPClient(f.server.HTTPClient)
	f.agents = lgtmv1connect.NewAgentServiceClient(httpClient, f.server.URL)
	f.signIns = lgtmv1connect.NewSignInServiceClient(httpClient, f.server.URL)
	f.usage = lgtmv1connect.NewUsageServiceClient(httpClient, f.server.URL)
	if !local {
		f.db = openObserver(t, f.server)
	}
	f.log = startLifecycleAgentLog(t, f.agents)
	f.tools = sprintSixTools(t, t.TempDir(), nil)
	return f
}

// setAccepted sets the tokens that every stand-in accepts from its next start or description on.
func (f *signInFixture) setAccepted(t *testing.T, tokens ...string) {
	t.Helper()
	f.mu.Lock()
	f.accept = nil
	for _, token := range tokens {
		f.accept = append(f.accept, signInDigest(token))
	}
	f.mu.Unlock()
}

func (f *signInFixture) accepted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.accept)
}

// addMachine joins, approves and starts one more machine. Its stand-in answers the harness scan.
func (f *signInFixture) addMachine(t *testing.T, name string, companion bool) *signInMachine {
	t.Helper()
	m := &signInMachine{f: f, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	m.relay = startRelayWithControls(t, f.server.Link(), relayControls{beforeReply: m.beforeReply})
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	installVersionProbe(t, &m.opts)
	m.home = m.opts.Getenv("HOME")
	m.root = filepath.Join(m.home, "repositories")
	m.scripts = filepath.Join(m.home, "scripts")
	m.markers = filepath.Join(m.home, "markers")
	if f.bubblewrap != "" {
		// A sibling folder gives the isolated adapter its own checked scenarios.
		m.scripts = filepath.Join(filepath.Dir(f.tools.AdapterPath), newPairedID())
	}
	for _, dir := range []string{m.root, m.scripts, m.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a folder of the machine's home.")
		}
	}
	plantOwnerClaude(t, m.home)
	if companion {
		standIn, err := os.ReadFile(f.tools.AdapterPath)
		if err != nil || os.WriteFile(filepath.Join(m.scripts, "claude"), standIn, 0o700) != nil {
			t.Fatal("Could not install the stand-in as the companion of Claude Code.")
		}
		m.setUsage(t, 10, 5)
	}
	m.writeDescription(t)
	joinOptions := m.opts
	joinOptions.Stderr = m.log.next
	if f.server.Environment()["LGTM_SERVER_PROFILE"] == "local" {
		token := relayToken(t, f.server.LocalJoinToken(t), m.relay.address)
		m.id = joinWithToken(t, joinOptions, m.relay.address, token)
	} else {
		m.id = join(t, f.page, joinOptions, m.relay.address)
	}
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 8)
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	m.opts.Runner.Bubblewrap = f.bubblewrap
	approve(t, f.page, m.id, name)
	m.run = startRunner(t, m.opts)
	waitForClient(t, f.page, m.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return m
}

// plantOwnerClaude writes the owner's own Claude Code files into a machine's home.
func plantOwnerClaude(t *testing.T, home string) {
	t.Helper()
	projects := filepath.Join(home, ".claude", "projects", "owner-project")
	credentials := `{"claudeAiOauth":{"accessToken":"` + signInOwnerToken + `","refreshToken":"owner-refresh"}}`
	if os.MkdirAll(projects, 0o700) != nil ||
		os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(credentials), 0o600) != nil ||
		os.WriteFile(filepath.Join(projects, "owner-session.jsonl"), []byte("{\"type\":\"owner\"}\n"), 0o600) != nil {
		t.Fatal("Could not plant the owner's own Claude Code files.")
	}
}

// ownerClaudeDigest is a digest of every file under the owner's .claude folder, with its name.
func ownerClaudeDigest(t *testing.T, home string) string {
	t.Helper()
	hash := sha256.New()
	root := filepath.Join(home, ".claude")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		hash.Write([]byte(rel + "\x00"))
		if entry.Type().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			hash.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal("Could not read the owner's .claude folder.")
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// beforeReply writes the stand-in's configuration of a start before the runner receives it.
func (m *signInMachine) beforeReply(ctx context.Context, frame *linkv1.OpenResponse) bool {
	command := frame.GetCommand()
	if command.GetDescribeHarness().GetSignInId() != "" {
		m.mu.Lock()
		hold := m.holdChecks
		m.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return false
			}
		}
	}
	start := command.GetStartAgent()
	if start == nil {
		return true
	}
	m.mu.Lock()
	hold, held := m.holdStarts, m.heldStart
	m.mu.Unlock()
	if hold != nil {
		select {
		case held <- struct{}{}:
		default:
		}
		select {
		case <-hold:
		case <-ctx.Done():
			return false
		}
	}
	id := command.GetId()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, written := m.commands[id]; written {
		return true
	}
	m.starts = append(m.starts, id)
	m.commands[id] = start
	if writeLifecycleFile(filepath.Join(m.scripts, id+".json"), m.config(id, start)) != nil {
		m.failed = true
	}
	return true
}

// The scan and the actual launch must offer the same governed Claude models.
// The harness defaults to Sonnet. The governed lead and the account select Opus.
func signInSession() itemSevenSession {
	session := modelPolicySession()
	session.models = []itemSevenOption{session.models[1], session.models[0]}
	// An overall chat of Claude Code runs in the mode default.
	session.modes = append(slices.Clone(session.modes), itemSevenOption{"default", "Default"})
	return session
}

// config is the configuration of a start: a session of its own in the harness folder, steering,
// resume and load, and the turns of the fixture's plan.
func (m *signInMachine) config(id string, start *linkv1.StartAgent) []byte {
	session := signInSession()
	config := signInStandIn{SignIns: signInStandInPart{Accept: m.f.accepted(), Report: m.marker(id, "sign-in.json"), Home: true}}
	config.Version = session.version
	config.Journal, config.Marks = m.marker(id, "journal"), m.marker(id, "")
	config.Steering, config.Resume, config.Load = true, true, true
	if start.GetGlobalChat() || m.f.bubblewrap != "" {
		// An isolated adapter cannot write markers outside its allowed folders.
		config.Journal, config.Marks, config.SignIns.Report = "", "", ""
	}
	if start.GetGlobalChat() {
		config.Journal = m.chatJournal(id, start)
	}
	config.SessionID = "sign-in-session-" + id
	if m.native {
		config.SignIns.Native = true
		config.SessionID = id
	}
	model := start.GetModelId()
	if model == "" {
		model = session.models[0].id
	}
	effort := start.GetEffortId()
	if effort == "" {
		effort = "medium"
	}
	config.Options = session.config(session.modes[0].id, model, effort, session.efforts)
	m.f.mu.Lock()
	plan := m.f.plan
	m.f.mu.Unlock()
	if plan != nil {
		config.Turns = plan(m, id, start)
	}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// holdSignInChecks keeps every check of a sign-in from the runner until the returned call.
func (m *signInMachine) holdSignInChecks(t *testing.T) func() {
	t.Helper()
	hold := make(chan struct{})
	m.mu.Lock()
	m.holdChecks = hold
	m.mu.Unlock()
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	return release
}

// holdAgentStarts keeps every start of an agent from the runner until the returned call. The channel
// hears of the first held start.
func (m *signInMachine) holdAgentStarts(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	hold, held := make(chan struct{}), make(chan struct{}, 1)
	m.mu.Lock()
	m.holdStarts, m.heldStart = hold, held
	m.mu.Unlock()
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	return held, release
}

// writeDescription writes the configuration of the machine's descriptions with the tokens that the
// stand-in accepts now.
func (m *signInMachine) writeDescription(t *testing.T) {
	t.Helper()
	session := signInSession()
	config := signInStandIn{SignIns: signInStandInPart{Accept: m.f.accepted()}}
	config.Version, config.SessionID = session.version, "sign-in-describe"
	config.Steering, config.Resume, config.Load = true, true, true
	config.Options = session.config(session.modes[0].id, session.models[0].id, "medium", session.efforts)
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
}

// setUsage writes the account and the two plan windows that the companion of Claude Code reports.
func (m *signInMachine) setUsage(t *testing.T, fiveHour, sevenDay float64) {
	t.Helper()
	body, err := json.Marshal(accountUsageClaude{Email: accountUsageEmailA, Organization: accountUsageOrg,
		Usage: claudeUsage(map[string]claudeWindow{"five_hour": {fiveHour, accountUsageHours(3)}, "seven_day": {sevenDay, accountUsageHours(100)}})})
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "usage-claude.json"), body) != nil {
		t.Fatal("Could not write the account of the companion.")
	}
}

func (m *signInMachine) marker(startID, name string) string {
	return filepath.Join(m.markers, startID+"-"+name)
}

// waitMarker waits until the stand-in of a start wrote a marker file.
func (m *signInMachine) waitMarker(t *testing.T, startID, name string) {
	t.Helper()
	waitFor(t, signInWait, "the stand-in to write "+name, func() bool {
		m.mu.Lock()
		failed := m.failed
		start := m.commands[startID]
		m.mu.Unlock()
		if failed {
			t.Fatal("The fixture could not write a start's configuration.")
		}
		_, err := os.Stat(m.marker(startID, name))
		if err != nil && name == "sign-in.json" && start != nil {
			if agent := m.f.log.latest(start.AgentId); agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
				t.Fatalf("The agent failed before the sign-in marker was written (%s).", agent.GetFailure().GetReason())
			}
		}
		return err == nil
	})
}

func (m *signInMachine) release(t *testing.T, startID, name string) {
	t.Helper()
	if writeLifecycleFile(m.marker(startID, name), nil) != nil {
		t.Fatal("Could not release the stand-in.")
	}
}

// seen reads what the stand-in of a start saw of its sign-in.
func (m *signInMachine) seen(t *testing.T, startID string) signInSeen {
	t.Helper()
	m.waitMarker(t, startID, "sign-in.json")
	var seen signInSeen
	data, err := os.ReadFile(m.marker(startID, "sign-in.json"))
	if err != nil || json.Unmarshal(data, &seen) != nil {
		t.Fatal("Could not read what the stand-in saw of its sign-in.")
	}
	return seen
}

// latestStart returns the newest start of an agent that the machine received, after the given
// count of the machine's starts.
func (m *signInMachine) latestStart(t *testing.T, agentID string, after int) (string, *linkv1.StartAgent) {
	t.Helper()
	var id string
	var start *linkv1.StartAgent
	waitFor(t, signInWait, "a start of the agent on the machine", func() bool {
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
func (m *signInMachine) startCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.starts)
}

// journal reads the frames that the stand-in of a start received.
func (m *signInMachine) journal(t *testing.T, startID string) []sprintSixFrame {
	t.Helper()
	return readSprintSixJournal(t, m.marker(startID, "journal"))
}

// chatJournal is the journal of a global chat's start. The chat can write into its own harness folder.
func (m *signInMachine) chatJournal(startID string, start *linkv1.StartAgent) string {
	key := sha256.Sum256([]byte(start.GetAgentId() + "\x00" + start.GetChatId()))
	return filepath.Join(m.opts.StateDir, "harness-homes", fmt.Sprintf("chat-%x", key), startID+"-journal")
}

// agentHome is the agent's own harness folder in the runner's state folder (rule 22).
func (m *signInMachine) agentHome(agentID string) string {
	return filepath.Join(m.opts.StateDir, "harness-homes", agentID)
}

// addRepository adds a new Git checkout of the machine as a repository and returns its identifier.
func (m *signInMachine) addRepository(t *testing.T) string {
	t.Helper()
	checkout, _, _ := gitCheckout(t)
	reply := requireAddReply(t, addFolder(t.Context(), m.f.projects, m.id, newPairedID(), checkout), m.id, checkout)
	return reply.GetRepository().GetId()
}

// rescan describes the machine's harnesses again, with the preferred sign-in of each harness.
func (m *signInMachine) rescan(t *testing.T) {
	t.Helper()
	m.writeDescription(t)
	if _, err := m.f.page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: m.id})); err != nil {
		t.Fatalf("The harness rescan failed (%s).", connect.CodeOf(err))
	}
}

// waitChoice waits until the machine's Claude Code choice is signed in or not.
func (m *signInMachine) waitChoice(t *testing.T, signedIn bool) {
	t.Helper()
	m.waitChoiceWithSignIn(t, signedIn, "")
}

func (m *signInMachine) waitChoiceWithSignIn(t *testing.T, signedIn bool, signInID string) {
	t.Helper()
	waitFor(t, signInWait, "the machine's description of Claude Code", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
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
			return choice.GetRunnerId() == m.id && choice.GetHarness() == "claude" && choice.Result != nil &&
				choice.GetDescription().GetSignedIn() == signedIn && (signInID == "" || choice.GetSignInId() == signInID)
		})
	})
}

func (m *signInMachine) hasMachineUsage(t *testing.T) bool {
	t.Helper()
	watch, err := m.f.usage.WatchAccountUsage(t.Context(), connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("Could not read the account watch: %v.", watch.Err())
	}
	return slices.ContainsFunc(watch.Msg().GetAll().GetAccounts(), func(account *webv1.AccountUsage) bool {
		return account.GetHarness() == "claude" && account.GetRunnerId() == m.id && account.GetSignInId() == ""
	})
}

// createLead creates a project on a repository, optionally with a named sign-in, and returns the
// lead.
func (m *signInMachine) createLead(t *testing.T, repositoryID, goal string, signInID *string) string {
	t.Helper()
	m.f.modelsOnce.Do(func() { m.f.server.KeepModelDefaults(t, newPairedID()) })
	var lead string
	waitFor(t, signInWait, "the machine to accept the project", func() bool {
		reply, err := m.f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
			RunnerId: m.id, RepositoryId: repositoryID, Goal: goal, Harness: "claude", SignInId: signInID}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a lead that should start (%s: %v).", connect.CodeOf(err), err)
		}
		lead = reply.Msg.GetLeadAgentId()
		return true
	})
	return lead
}

// addSignIn adds a Claude Code sign-in with a token, or without one when the token is empty.
func (f *signInFixture) addSignIn(t *testing.T, name, token string) string {
	t.Helper()
	request := &webv1.AddSignInRequest{Harness: "claude", Name: name}
	if token != "" {
		request.Secret = &webv1.AddSignInRequest_ClaudeToken{ClaudeToken: token}
	}
	reply, err := f.signIns.AddSignIn(t.Context(), keyed(request))
	if err != nil {
		t.Fatalf("AddSignIn failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg.GetSignIn().GetId()
}

// replace gives a Claude Code sign-in a new token.
func (f *signInFixture) replace(t *testing.T, id, token string) {
	t.Helper()
	if _, err := f.signIns.ReplaceSignInSecret(t.Context(), keyed(&webv1.ReplaceSignInSecretRequest{
		SignInId: id, Secret: &webv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: token}})); err != nil {
		t.Fatalf("ReplaceSignInSecret failed (%s: %v).", connect.CodeOf(err), err)
	}
}

// signIn returns the sign-in as a new watch shows it.
func (f *signInFixture) signIn(t *testing.T, id string) *webv1.SignIn {
	t.Helper()
	for _, signIn := range signInsOf(t, f.signIns) {
		if signIn.GetId() == id {
			return signIn
		}
	}
	return nil
}

// machineState returns the state of a sign-in on a machine as the watch shows it.
func (f *signInFixture) machineState(t *testing.T, signInID, machineID string) webv1.SignInMachineState {
	t.Helper()
	for _, machine := range f.signIn(t, signInID).GetMachines() {
		if machine.GetRunnerId() == machineID {
			return machine.GetState()
		}
	}
	return webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_UNSPECIFIED
}

// waitState waits until a sign-in shows a state on a machine.
func (f *signInFixture) waitState(t *testing.T, signInID, machineID string, want webv1.SignInMachineState) {
	t.Helper()
	var last webv1.SignInMachineState
	deadline := time.Now().Add(fixtureWait(t, signInWait))
	for {
		last = f.machineState(t, signInID, machineID)
		if last == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("The sign-in shows %s on the machine, want %s.", last, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// thread reads one snapshot of an agent's thread.
func (f *signInFixture) thread(t *testing.T, agentID string) []*webv1.ThreadItem {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := f.agents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	return watch.Msg().GetAll().GetItems()
}

// waitNote waits for a note of a kind in an agent's thread and returns it.
func (f *signInFixture) waitNote(t *testing.T, agentID, what string, kind webv1.ThreadNoteKind) *webv1.ThreadNote {
	t.Helper()
	var note *webv1.ThreadNote
	waitFor(t, signInWait, what, func() bool {
		for _, item := range f.thread(t, agentID) {
			if item.GetNote().GetKind() == kind {
				note = item.GetNote()
			}
		}
		return note != nil
	})
	return note
}

// send sends the owner's message to an agent.
func (f *signInFixture) send(t *testing.T, agentID, text string) {
	t.Helper()
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: agentID, Text: text})); err != nil {
		t.Fatalf("SendMessage failed (%s: %v).", connect.CodeOf(err), err)
	}
}

// stop stops an agent as the owner's Stop does, and waits until it stopped.
func (f *signInFixture) stop(t *testing.T, agentID string) {
	t.Helper()
	if _, err := f.agents.StopAgent(t.Context(), keyed(&webv1.StopAgentRequest{AgentId: agentID})); err != nil {
		t.Fatalf("StopAgent failed (%s).", connect.CodeOf(err))
	}
	f.log.wait(t, signInWait, "the agent to stop", agentID, lifecycleStopped)
}

// resume resumes an agent without a message. A machine that has just connected answers
// unavailable while it checks its running agents, and the website tries again.
func (f *signInFixture) resume(t *testing.T, agentID string) {
	t.Helper()
	var refused error
	waitFor(t, signInWait, "the machine to accept the resume", func() bool {
		_, refused = f.agents.ResumeAgent(t.Context(), keyed(&webv1.ResumeAgentRequest{AgentId: agentID}))
		return connect.CodeOf(refused) != connect.CodeUnavailable
	})
	if refused != nil {
		t.Fatalf("ResumeAgent failed (%s: %v).", connect.CodeOf(refused), refused)
	}
}

// idle waits until an agent is idle.
func (f *signInFixture) idle(t *testing.T, agentID, what string) {
	t.Helper()
	f.log.wait(t, signInWait, what, agentID, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})
}

// idleAgain waits until an agent that was started again is idle. The watch can still show the agent as it
// was idle before that start, so the start must be a later one than since.
func (f *signInFixture) idleAgain(t *testing.T, agentID, what string, since *timestamppb.Timestamp) {
	t.Helper()
	f.log.wait(t, signInWait, what, agentID, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil && agent.GetStartedAt().AsTime().After(since.AsTime())
	})
}

// requireNoSecret fails when a dump of the database, a runner's state folder, a log of either
// program, or a thread holds any form of the secret.
func (f *signInFixture) requireNoSecret(t *testing.T, secret string, machines []*signInMachine, agents ...string) {
	t.Helper()
	forms := signInForms(secret)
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
				t.Fatalf("The table %s holds a form of the secret.", table)
			}
		}
	}
	holds := func(text []byte) bool {
		return slices.ContainsFunc(forms, func(form string) bool { return bytes.Contains(text, []byte(form)) })
	}
	if holds([]byte(f.serverLog.String())) {
		t.Fatal("The server's log holds a form of the secret.")
	}
	for _, m := range machines {
		if holds([]byte(m.log.String())) {
			t.Fatal("A runner's log holds a form of the secret.")
		}
		err := filepath.WalkDir(m.opts.StateDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err == nil && holds(data) {
				rel, _ := filepath.Rel(m.opts.StateDir, path)
				t.Fatalf("The runner's file %s holds a form of the secret.", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal("Could not read the runner's state folder.")
		}
	}
	for _, agentID := range agents {
		for _, item := range f.thread(t, agentID) {
			if data, err := protojson.Marshal(item); err != nil || holds(data) {
				t.Fatal("A thread holds a form of the secret.")
			}
		}
	}
}

// homes lists the folders of harness-homes in a machine's state folder.
func (m *signInMachine) homes(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(m.opts.StateDir, "harness-homes"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal("Could not read the runner's harness folders.")
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// requireInside fails unless path lies inside root.
func requireInside(t *testing.T, path, root, what string) {
	t.Helper()
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("%s is not inside the runner's state folder.", what)
	}
}

// waitStopped waits until an agent stopped, without the owner's Stop.
func (f *signInFixture) waitStopped(t *testing.T, agentID, what string) *webv1.Agent {
	t.Helper()
	return f.log.wait(t, signInWait, what, agentID, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && !agent.GetStopping()
	})
}

// hasText reports whether a thread holds an item whose text contains the text.
func hasText(items []*webv1.ThreadItem, text string) bool {
	return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return strings.Contains(item.GetText(), text) })
}

// update changes a sign-in as the account's row does.
func (f *signInFixture) update(t *testing.T, request *webv1.UpdateSignInRequest) {
	t.Helper()
	if _, err := f.signIns.UpdateSignIn(t.Context(), keyed(request)); err != nil {
		t.Fatalf("UpdateSignIn failed (%s: %v).", connect.CodeOf(err), err)
	}
}

// check describes the harness with the sign-in on each machine where it can be used.
func (f *signInFixture) check(t *testing.T, signInID string) {
	t.Helper()
	if _, err := f.signIns.CheckSignIn(t.Context(), keyed(&webv1.CheckSignInRequest{SignInId: signInID})); err != nil {
		t.Fatalf("CheckSignIn failed (%s).", connect.CodeOf(err))
	}
}

// waitAccount waits until the account watch holds exactly one row of the sign-in, with the two
// windows' used shares in basis points, and no row of a machine's own Claude Code account.
func (f *signInFixture) waitAccount(t *testing.T, signInID, what string, fiveHour, sevenDay uint32) {
	t.Helper()
	var rows []*webv1.AccountUsage
	deadline := time.Now().Add(fixtureWait(t, signInWait))
	for {
		rows = nil
		ctx, cancel := fixtureContext(t, 10*time.Second)
		watch, err := f.usage.WatchAccountUsage(ctx, connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
		if err == nil && watch.Receive() {
			for _, account := range watch.Msg().GetAll().GetAccounts() {
				if account.GetHarness() == "claude" {
					rows = append(rows, account)
				}
			}
		}
		if watch != nil {
			_ = watch.Close()
		}
		cancel()
		var mine []*webv1.AccountUsage
		others := 0
		for _, row := range rows {
			switch {
			case row.GetSignInId() == signInID:
				mine = append(mine, row)
			case row.GetSignInId() == "":
				others++
			}
		}
		if len(mine) == 1 && others == 0 &&
			accountUsageLimit(mine[0], "five_hour").GetUsedBasisPoints() == fiveHour &&
			accountUsageLimit(mine[0], "seven_day").GetUsedBasisPoints() == sevenDay {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Waiting for %s: the account watch shows %d rows of Claude Code: %v.", what, len(rows), rows)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// prefer marks the sign-in for new agents on the machine, as "Use for new agents on" does.
func (f *signInFixture) prefer(t *testing.T, signInID, machineID string, preferred bool) {
	t.Helper()
	if _, err := f.signIns.SetMachinePreferred(t.Context(), keyed(&webv1.SetMachinePreferredRequest{
		SignInId: signInID, RunnerId: machineID, Preferred: preferred})); err != nil {
		t.Fatalf("SetMachinePreferred failed (%s: %v).", connect.CodeOf(err), err)
	}
}

// requireCall waits for the record of a tool call of a start's stand-in and fails unless the call
// succeeded.
func (m *signInMachine) requireCall(t *testing.T, startID, name string) {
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

// workerWithTask waits for the worker of a lead that holds a task.
func (f *signInFixture) workerWithTask(t *testing.T, lead, task string) string {
	t.Helper()
	var found string
	waitFor(t, signInWait, "the worker with the task "+task, func() bool {
		f.log.mu.Lock()
		defer f.log.mu.Unlock()
		for _, record := range f.log.records {
			if record.GetStartedByAgentId() == lead && record.GetTask() == task {
				found = record.GetId()
			}
		}
		return found != ""
	})
	return found
}
