package linktest

import (
	"bytes"
	"context"
	"crypto/sha256"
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

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

// The paired checks G7 to G9 of stage 2, part 6, sprint B: the server holds every sign-in of Codex
// (docs/specs/2026-12-02-server-holds-every-sign-in-design.md, "How part 6 is proven done").
//
// They use the server, the sign-in calls and the helpers of the fixture of G1 to G6
// (sign_ins_fixture_test.go). Each machine here is a real runner behind a relay of its own, with
// the stand-in of testdata/stand-in in three roles:
//
//   - the Codex adapter of a start (codex.go and signins.go). It reads its home from CODEX_HOME, or
//     from the owner's .codex without it, signs in with auth.json there, and reports what it saw;
//   - the pinned codex app-server of a device sign-in, from a copy named codex in the scripts folder
//     that the scripted launch offers the runner (codex.go). It shows the address and the code of
//     device-codex.json, and completes the sign-in when the check approves it;
//   - the same app-server for the reading of an account (usage.go).
//
// Every machine's home holds the owner's own files, as the design's checks plant them:
// .claude/.credentials.json and .claude/projects, and .codex/auth.json, .codex/AGENTS.md, a skill
// under .codex/skills, and a .codex/config.toml with a tool server lgtm and one other tool server.
//
// The checks act through the calls that the website makes. The browser specs of
// s2-signin-web-codex cover the dialog itself; these checks read what that dialog shows from the
// watch of sign-ins. Each check builds the real runner and the stand-in once, which takes most of
// its time on a loaded host, and then runs whole sign-ins and starts, so each takes longer than 20
// seconds. G9 also waits for the runner's look at the session files, which it takes every 15
// seconds (codexSessionInterval in src/runner/internal/agents/signin_codex.go).

const (
	noSession = webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION

	attemptWaiting   = webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER
	attemptSignedIn  = webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN
	attemptCancelled = webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED
	attemptExpired   = webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_EXPIRED

	// codexDeviceURL is the address of the device sign-in of the pinned Codex 0.172.0, whose host
	// the runner accepts (rule 53).
	codexDeviceURL = "https://auth.openai.com/codex/device"
	// codexRenewText is the prompt at which the stand-in writes its renewal.
	codexRenewText = "renew your sign-in"
	// codexHomeConfig is an agent's Codex home: the credential store of rule 25 and the default
	// compaction threshold that Studio adds to a managed start (docs/features.md, 2026-12-16).
	codexHomeConfig = "cli_auth_credentials_store = \"file\"\nmodel_auto_compact_token_limit = 400000\n"
	// codexOwnerConfig is the owner's own config.toml, with a server lgtm and one other server.
	codexOwnerConfig = "model = \"owner-model\"\n\n[mcp_servers.lgtm]\ncommand = \"owner-lgtm\"\nstartup_timeout_sec = 99\n\n[mcp_servers.owner-tools]\ncommand = \"owner-tools\"\n"
)

// codexTokens are the tokens of one Codex session of the checks.
type codexTokens struct {
	ID, Access, Refresh string
}

// codexTokensFor makes the tokens of a session, each long enough for the filter to mask it.
func codexTokensFor(name string) codexTokens {
	return codexTokens{
		ID:      "codex-id-token-" + name + "-0123456789abcdefghijklmnopqrstuvwxyz",
		Access:  "codex-access-token-" + name + "-0123456789abcdefghijklmnopqrstuvwxyz",
		Refresh: "codex-refresh-token-" + name + "-0123456789abcdefghijklmnopqrstuvwxyz",
	}
}

// document is the session document auth.json that Codex writes with these tokens.
func (c codexTokens) document() []byte {
	body, err := json.Marshal(map[string]any{
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{"id_token": c.ID, "access_token": c.Access, "refresh_token": c.Refresh,
			"account_id": "codex-account-fixture"},
		"last_refresh": "2026-12-02T00:00:00Z",
	})
	if err != nil {
		panic("the session document cannot be encoded")
	}
	return body
}

func (c codexTokens) secrets() []string { return []string{c.ID, c.Access, c.Refresh} }

// codexSeen is what the stand-in reports of a Codex start (testdata/stand-in/signins.go).
type codexSeen struct {
	TokenSHA256  string   `json:"token_sha256"`
	Accepted     bool     `json:"accepted"`
	Codex        bool     `json:"codex"`
	CodexHome    string   `json:"codex_home"`
	ConfigKeys   []string `json:"config_keys"`
	Instructions bool     `json:"instructions"`
	Skills       bool     `json:"skills"`
	Servers      []string `json:"servers"`
	LgtmKeys     []string `json:"lgtm_keys"`
	RunnerKeys   []string `json:"runner_keys"`
}

// codexStandIn is the stand-in's configuration of a Codex start.
type codexStandIn struct {
	sprintSevenConfig
	Codex   bool            `json:"codex"`
	SignIns codexStandInPin `json:"sign_ins"`
}

type codexStandInPin struct {
	Accept  []string        `json:"accept"`
	Report  string          `json:"report,omitempty"`
	Renew   json.RawMessage `json:"renew,omitempty"`
	RenewOn string          `json:"renew_on,omitempty"`
}

// codexDeviceFile is device-codex.json of the stand-in's app-server.
type codexDeviceFile struct {
	VerificationURL string          `json:"verification_url"`
	UserCode        string          `json:"user_code"`
	Approve         string          `json:"approve"`
	Session         json.RawMessage `json:"session"`
}

// codexMachine is one real runner with Codex behind its own relay.
type codexMachine struct {
	f       *signInFixture
	id      string
	opts    runnertest.Options
	log     *rawLog
	relay   *relay
	run     *runningRunner
	home    string
	scripts string
	markers string

	mu       sync.Mutex
	starts   []string
	commands map[string]*linkv1.StartAgent
	failed   bool
	// renew is the renewal that the next Codex starts write at the prompt codexRenewText.
	renew []byte
	// attempts counts the device sign-ins, so that each has its own approval file.
	attempts int
}

// addCodexMachine joins, approves and starts a machine on which Codex and Claude Code are found.
// No sign-in of either works there until the server hands one out.
func (f *signInFixture) addCodexMachine(t *testing.T, name string) *codexMachine {
	t.Helper()
	m := &codexMachine{f: f, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	m.relay = startRelayWithControls(t, f.server.Link(), relayControls{beforeReply: m.beforeReply})
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	installVersionProbe(t, &m.opts)
	m.home = m.opts.Getenv("HOME")
	m.scripts = filepath.Join(m.home, "scripts")
	m.markers = filepath.Join(m.home, "markers")
	root := filepath.Join(m.home, "repositories")
	for _, dir := range []string{root, m.scripts, m.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a folder of the machine's home.")
		}
	}
	plantOwnerClaude(t, m.home)
	plantOwnerCodex(t, m.home)
	// The scan finds Codex through a small program on the search path, as in sprint 8.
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
	m.setDevice(t, codexTokensFor("unused"))
	m.writeDescription(t)
	joinOptions := m.opts
	joinOptions.Stderr = m.log.next
	m.id = join(t, f.page, joinOptions, m.relay.address)
	writeItemSevenSettings(t, m.opts.StateDir, root, 8)
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	approve(t, f.page, m.id, name)
	m.run = startRunner(t, m.opts)
	waitForClient(t, f.page, m.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return m
}

// plantOwnerCodex writes the owner's own Codex files into a machine's home.
func plantOwnerCodex(t *testing.T, home string) {
	t.Helper()
	codex := filepath.Join(home, ".codex")
	skill := filepath.Join(codex, "skills", "owner-skill")
	if os.MkdirAll(skill, 0o700) != nil ||
		os.WriteFile(filepath.Join(codex, "auth.json"), codexTokensFor("owner").document(), 0o600) != nil ||
		os.WriteFile(filepath.Join(codex, "AGENTS.md"), []byte("The owner's own instructions.\n"), 0o600) != nil ||
		os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: owner-skill\n---\nThe owner's skill.\n"), 0o600) != nil ||
		os.WriteFile(filepath.Join(codex, "config.toml"), []byte(codexOwnerConfig), 0o600) != nil {
		t.Fatal("Could not plant the owner's own Codex files.")
	}
}

// folderDigest is a digest of every file under a folder, with its name.
func folderDigest(t *testing.T, root string) string {
	t.Helper()
	hash := sha256.New()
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
		t.Fatal("Could not read the owner's folder.")
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// beforeReply writes the stand-in's configuration of a start before the runner receives it.
func (m *codexMachine) beforeReply(_ context.Context, frame *linkv1.OpenResponse) bool {
	command := frame.GetCommand()
	start := command.GetStartAgent()
	if start == nil {
		return true
	}
	id := command.GetId()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, written := m.commands[id]; written {
		return true
	}
	m.starts = append(m.starts, id)
	m.commands[id] = start
	config := codexStandIn{Codex: start.GetHarness() == "codex",
		SignIns: codexStandInPin{Accept: m.f.accepted(), Report: m.marker(id, "sign-in.json")}}
	if config.Codex && m.renew != nil {
		config.SignIns.Renew, config.SignIns.RenewOn = m.renew, codexRenewText
	}
	session := itemSevenSmallSession()
	config.Version = session.version
	config.Journal, config.Marks = m.marker(id, "journal"), m.marker(id, "")
	config.Steering, config.Resume, config.Load = true, true, true
	config.SessionID = "codex-sign-in-session-" + id
	config.Options = sprintEightCodexOptions()
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, id+".json"), body) != nil {
		m.failed = true
	}
	return true
}

// writeDescription writes the configuration of the machine's descriptions, which offers the modes
// of both harnesses and accepts the sessions that every stand-in accepts now.
func (m *codexMachine) writeDescription(t *testing.T) {
	t.Helper()
	session := modelPolicySession()
	session.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	config := codexStandIn{SignIns: codexStandInPin{Accept: m.f.accepted()}}
	config.Version, config.SessionID = session.version, "codex-sign-in-describe"
	config.Steering, config.Resume, config.Load = true, true, true
	config.Options = session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
}

// setDevice writes device-codex.json for the next device sign-in, with a new approval file, and
// returns that file.
func (m *codexMachine) setDevice(t *testing.T, tokens codexTokens) string {
	t.Helper()
	m.mu.Lock()
	m.attempts++
	approval := filepath.Join(m.markers, fmt.Sprintf("approve-%d", m.attempts))
	code := fmt.Sprintf("CODE-%04d", m.attempts)
	m.mu.Unlock()
	body, err := json.Marshal(codexDeviceFile{VerificationURL: codexDeviceURL, UserCode: code, Approve: approval,
		Session: tokens.document()})
	if err != nil || writeLifecycleFile(filepath.Join(m.scripts, "device-codex.json"), body) != nil {
		t.Fatal("Could not write the device sign-in of the stand-in.")
	}
	return approval
}

func (m *codexMachine) marker(startID, name string) string {
	return filepath.Join(m.markers, startID+"-"+name)
}

// seen reads what the stand-in of a start saw of its sign-in and its home.
func (m *codexMachine) seen(t *testing.T, startID string) codexSeen {
	t.Helper()
	path := m.marker(startID, "sign-in.json")
	waitFor(t, signInWait, "the stand-in to report its sign-in", func() bool {
		m.mu.Lock()
		failed := m.failed
		m.mu.Unlock()
		if failed {
			t.Fatal("The fixture could not write a start's configuration.")
		}
		_, err := os.Stat(path)
		return err == nil
	})
	var seen codexSeen
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &seen) != nil {
		t.Fatal("Could not read what the stand-in saw of its sign-in.")
	}
	return seen
}

// latestStart returns the newest start of an agent that the machine received after the given
// count of the machine's starts.
func (m *codexMachine) latestStart(t *testing.T, agentID string, after int) (string, *linkv1.StartAgent) {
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

// startsOf counts the starts of an agent that the machine received.
func (m *codexMachine) startsOf(agentID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, start := range m.commands {
		if start.GetAgentId() == agentID {
			count++
		}
	}
	return count
}

// agentHome is the agent's own harness folder in the runner's state folder (rule 22).
func (m *codexMachine) agentHome(agentID string) string {
	return filepath.Join(m.opts.StateDir, "harness-homes", agentID)
}

// sessionFolder is the machine's folder of a Codex session (rule 18).
func (m *codexMachine) sessionFolder(signInID string) string {
	return filepath.Join(m.opts.StateDir, "sign-ins", "codex", signInID)
}

// createCodexLead creates a project whose lead runs on Codex with the preferred sign-in.
func (m *codexMachine) createCodexLead(t *testing.T, goal string) string {
	t.Helper()
	checkout, _, _ := gitCheckout(t)
	repository := requireAddReply(t, addFolder(t.Context(), m.f.projects, m.id, newPairedID(), checkout), m.id, checkout).GetRepository().GetId()
	m.f.modelsOnce.Do(func() { m.f.server.KeepModelDefaults(t, newPairedID()) })
	var lead string
	waitFor(t, signInWait, "the machine to accept the Codex project", func() bool {
		reply, err := m.f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
			RunnerId: m.id, RepositoryId: repository, Goal: goal, Harness: "codex"}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a Codex lead that should start (%s: %v).", connect.CodeOf(err), err)
		}
		lead = reply.Msg.GetLeadAgentId()
		return true
	})
	return lead
}

// deviceSignIn starts the device sign-in of a sign-in on the machine, as "Sign in here" and
// "Sign in on {machine}" do for Codex, and returns the attempt.
func (f *signInFixture) deviceSignIn(t *testing.T, signInID string, m *codexMachine) string {
	t.Helper()
	var attempt string
	waitFor(t, signInWait, "the machine to accept the device sign-in", func() bool {
		reply, err := f.signIns.StartMachineSignIn(t.Context(), keyed(&webv1.StartMachineSignInRequest{
			SignInId: signInID, RunnerId: m.id, Method: webv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE}))
		if connect.CodeOf(err) == connect.CodeFailedPrecondition || connect.CodeOf(err) == connect.CodeUnavailable {
			// The machine's description of Codex may not have arrived yet.
			return false
		}
		if err != nil {
			t.Fatalf("StartMachineSignIn failed (%s: %v).", connect.CodeOf(err), err)
		}
		attempt = reply.Msg.GetAttempt().GetId()
		return true
	})
	return attempt
}

// waitAttempt waits until the watch shows the attempt of a sign-in in a state, and returns it. An
// attempt waits for the owner as soon as its command settled; the wait for that state also waits
// for the code, which the machine reports after it.
func (f *signInFixture) waitAttempt(t *testing.T, signInID, attemptID string, want webv1.SignInAttemptState) *webv1.SignInAttempt {
	t.Helper()
	var last *webv1.SignInAttempt
	deadline := time.Now().Add(fixtureWait(t, signInWait))
	for {
		last = f.signIn(t, signInID).GetAttempt()
		if last.GetId() == attemptID && last.GetState() == want && (want != attemptWaiting || last.GetUserCode() != "") {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("The attempt shows %s (%q), want %s.", last.GetState(), last.GetErrorMessage(), want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// signInWithDevice runs a whole device sign-in of a session on the machine, from the code to
// "Works".
func (f *signInFixture) signInWithDevice(t *testing.T, signInID string, m *codexMachine, tokens codexTokens) {
	t.Helper()
	approval := m.setDevice(t, tokens)
	attempt := f.deviceSignIn(t, signInID, m)
	f.waitAttempt(t, signInID, attempt, attemptWaiting)
	if writeLifecycleFile(approval, nil) != nil {
		t.Fatal("Could not approve the code.")
	}
	f.waitAttempt(t, signInID, attempt, attemptSignedIn)
	f.waitState(t, signInID, m.id, works)
}

// sessionRevision is the server's revision of a machine's session of a sign-in, and whether the
// server holds that session.
func (f *signInFixture) sessionRevision(t *testing.T, signInID, machineID string) (int64, bool) {
	t.Helper()
	var revision int64
	var held bool
	err := f.db.QueryRow(t.Context(), `
SELECT coalesce(max(session_revision), 0), coalesce(bool_or(has_session), false)
FROM sign_in_machines WHERE sign_in_id = $1 AND machine_id = $2`, signInID, machineID).Scan(&revision, &held)
	if err != nil {
		t.Fatalf("Could not read the session's revision: %v.", err)
	}
	return revision, held
}

// requireNoCodexSecret fails when a table of the database, a log of either program, a thread, or a
// file of a runner's state folder outside its session files holds a form of a secret. The session
// files hold the session by design (rule 18).
func (f *signInFixture) requireNoCodexSecret(t *testing.T, secrets []string, machines []*codexMachine, agents ...string) {
	t.Helper()
	var forms []string
	for _, secret := range secrets {
		forms = append(forms, signInForms(secret)...)
	}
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
				t.Fatalf("The table %s holds a form of a Codex token.", table)
			}
		}
	}
	holds := func(text []byte) bool {
		return slices.ContainsFunc(forms, func(form string) bool { return bytes.Contains(text, []byte(form)) })
	}
	if holds([]byte(f.serverLog.String())) {
		t.Fatal("The server's log holds a form of a Codex token.")
	}
	for _, m := range machines {
		if holds([]byte(m.log.String())) {
			t.Fatal("A runner's log holds a form of a Codex token.")
		}
		sessions := filepath.Join(m.opts.StateDir, "sign-ins", "codex")
		err := filepath.WalkDir(m.opts.StateDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if entry.IsDir() && path == sessions {
				return filepath.SkipDir
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			if data, err := os.ReadFile(path); err == nil && holds(data) {
				rel, _ := filepath.Rel(m.opts.StateDir, path)
				t.Fatalf("The runner's file %s holds a form of a Codex token.", rel)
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
				t.Fatal("A thread holds a form of a Codex token.")
			}
		}
	}
}

// addCodexSignIn adds a Codex sign-in, which holds no secret until a machine signs it in.
func (f *signInFixture) addCodexSignIn(t *testing.T, name string) string {
	t.Helper()
	reply, err := f.signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{Harness: "codex", Name: name}))
	if err != nil {
		t.Fatalf("AddSignIn of Codex failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg.GetSignIn().GetId()
}

// waitAttemptGone waits until no device sign-in runs on the machine: each one runs in a harness
// folder describe-* of its own, which goes with it (rule 27).
func (m *codexMachine) waitAttemptGone(t *testing.T) {
	t.Helper()
	waitFor(t, signInWait, "the device sign-in to end on the machine", func() bool {
		entries, err := os.ReadDir(filepath.Join(m.opts.StateDir, "harness-homes"))
		if err != nil {
			return os.IsNotExist(err)
		}
		return !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return strings.HasPrefix(entry.Name(), "describe-") })
	})
}

// codexLog counts the requests of a method that the machine's app-server received.
func (m *codexMachine) codexLog(method string) int {
	data, _ := os.ReadFile(filepath.Join(m.scripts, "usage-codex.log"))
	count := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if line == method {
			count++
		}
	}
	return count
}

// G7. A Codex sign-in through the device code. The owner adds a Codex sign-in and picks a machine.
// The page shows the stand-in's address and its code, which the watch of sign-ins carries. When the
// stand-in completes, the machine shows "Works", and a Codex lead starts there with the session. A
// second machine shows "No session" until its own device sign-in. A cancelled attempt and an
// expired attempt leave no session.
func TestCodexSignInThroughTheDeviceCode(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	first, second := codexTokensFor("studio"), codexTokensFor("laptop")
	f.setAccepted(t, first.Access, second.Access)
	studio := f.addCodexMachine(t, "Studio")
	laptop := f.addCodexMachine(t, "Laptop")
	work := f.addCodexSignIn(t, "Work")
	for _, m := range []*codexMachine{studio, laptop} {
		f.waitState(t, work, m.id, noSession)
	}

	// The owner picks Studio. The page shows the stand-in's address as a link and its code.
	approval := studio.setDevice(t, first)
	attempt := f.deviceSignIn(t, work, studio)
	shown := f.waitAttempt(t, work, attempt, attemptWaiting)
	if shown.GetRunnerId() != studio.id || shown.GetVerificationUrl() != codexDeviceURL || shown.GetUserCode() != "CODE-0002" {
		t.Fatalf("The waiting attempt shows %q and %q on %q, want the stand-in's address and code on Studio.",
			shown.GetVerificationUrl(), shown.GetUserCode(), shown.GetRunnerId())
	}
	if _, held := f.sessionRevision(t, work, studio.id); held {
		t.Fatal("The server holds a session before the owner approved the code.")
	}
	runPairedBrowser(t, f.server.URL, "show the pending Codex device sign-in", codexDeviceBrowserScript,
		"LGTM_DEVICE_ADDRESS="+codexDeviceURL, "LGTM_DEVICE_CODE=CODE-0002")
	if writeLifecycleFile(approval, nil) != nil {
		t.Fatal("Could not approve the code.")
	}
	done := f.waitAttempt(t, work, attempt, attemptSignedIn)
	if done.VerificationUrl != nil || done.UserCode != nil {
		t.Error("The ended attempt still shows the address or the code.")
	}
	f.waitState(t, work, studio.id, works)
	if revision, held := f.sessionRevision(t, work, studio.id); !held || revision != 1 {
		t.Fatalf("The server holds Studio's session %v at revision %d, want revision 1.", held, revision)
	}
	studio.waitAttemptGone(t)
	if f.machineState(t, work, laptop.id) != noSession {
		t.Fatal("The second machine received the first machine's session.")
	}

	// A cancelled attempt on the second machine leaves no session.
	cancelled := laptop.setDevice(t, second)
	attempt = f.deviceSignIn(t, work, laptop)
	f.waitAttempt(t, work, attempt, attemptWaiting)
	if _, err := f.signIns.CancelMachineSignIn(t.Context(), keyed(&webv1.CancelMachineSignInRequest{AttemptId: attempt})); err != nil {
		t.Fatalf("CancelMachineSignIn failed (%s: %v).", connect.CodeOf(err), err)
	}
	f.waitAttempt(t, work, attempt, attemptCancelled)
	waitFor(t, signInWait, "the app-server to receive account/login/cancel", func() bool {
		return laptop.codexLog("account/login/cancel") == 1
	})
	laptop.waitAttemptGone(t)
	if writeLifecycleFile(cancelled, nil) != nil {
		t.Fatal("Could not approve the cancelled code.")
	}

	// An expired attempt leaves no session, also when the owner approves it late. The attempt's
	// 15 minutes are moved into the past instead of waited for.
	late := laptop.setDevice(t, second)
	attempt = f.deviceSignIn(t, work, laptop)
	f.waitAttempt(t, work, attempt, attemptWaiting)
	if _, err := f.db.Exec(t.Context(), `UPDATE sign_in_attempts SET expires_at = clock_timestamp() - interval '1 second' WHERE id = $1`, attempt); err != nil {
		t.Fatalf("Could not move the attempt's expiry: %v.", err)
	}
	f.waitAttempt(t, work, attempt, attemptExpired)
	if writeLifecycleFile(late, nil) != nil {
		t.Fatal("Could not approve the expired code.")
	}
	laptop.waitAttemptGone(t)
	if _, held := f.sessionRevision(t, work, laptop.id); held {
		t.Fatal("A cancelled or expired attempt left a session on the server.")
	}
	if f.machineState(t, work, laptop.id) != noSession {
		t.Fatal("The second machine does not show \"No session\" after a cancelled and an expired attempt.")
	}
	if _, err := os.Stat(laptop.sessionFolder(work)); !os.IsNotExist(err) {
		t.Fatal("A cancelled or expired attempt left a session file on the machine.")
	}

	// The second machine's own device sign-in gives it its own session (rules 5 and 58).
	f.signInWithDevice(t, work, laptop, second)
	data, err := os.ReadFile(filepath.Join(laptop.sessionFolder(work), "auth.json"))
	if err != nil || !bytes.Contains(data, []byte(second.Access)) || bytes.Contains(data, []byte(first.Access)) {
		t.Fatal("The second machine does not hold its own session.")
	}
	f.waitState(t, work, studio.id, works)

	// A Codex lead starts on Studio with the session of the device sign-in.
	lead := studio.createCodexLead(t, "codex device sign-in goal")
	startID, start := studio.latestStart(t, lead, 0)
	if start.GetSignInId() != work {
		t.Fatalf("The Codex lead's start names the sign-in %q, want %q.", start.GetSignInId(), work)
	}
	seen := studio.seen(t, startID)
	if !seen.Codex || !seen.Accepted || seen.TokenSHA256 != signInDigest(first.Access) {
		t.Fatal("The Codex lead did not sign in with the session of the device sign-in.")
	}
	f.idle(t, lead, "the Codex lead to answer its first prompt")
}

// G8. The owner's Codex folder stays apart. The stand-in reports a CODEX_HOME inside the runner's
// state folder, a config.toml with only Studio's two keys, and no AGENTS.md or skills. The session holds
// one tool server, lgtm, with the agent supervisor's keys. The owner's .codex folder is unchanged after a
// turn.
func TestCodexOwnerFolderStaysApart(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	session := codexTokensFor("studio")
	f.setAccepted(t, session.Access)
	studio := f.addCodexMachine(t, "Studio")
	owner := folderDigest(t, filepath.Join(studio.home, ".codex"))
	work := f.addCodexSignIn(t, "Work")
	f.signInWithDevice(t, work, studio, session)

	lead := studio.createCodexLead(t, "codex owner folder goal")
	startID, _ := studio.latestStart(t, lead, 0)
	seen := studio.seen(t, startID)
	if !seen.Accepted {
		t.Fatal("The Codex lead did not sign in with the server's session.")
	}
	if seen.CodexHome != studio.agentHome(lead) {
		t.Fatalf("The Codex lead ran with CODEX_HOME %q, want the agent's own folder.", seen.CodexHome)
	}
	requireInside(t, seen.CodexHome, studio.opts.StateDir, "CODEX_HOME")
	if !slices.Equal(seen.ConfigKeys, []string{"cli_auth_credentials_store", "model_auto_compact_token_limit"}) {
		t.Fatalf("The agent's config.toml holds the keys %v, want only the credential store and the compaction threshold.", seen.ConfigKeys)
	}
	if data, err := os.ReadFile(filepath.Join(seen.CodexHome, "config.toml")); err != nil || string(data) != codexHomeConfig {
		t.Fatal("The agent's config.toml is not exactly the credential store of rule 25 and the default compaction threshold.")
	}
	if seen.Instructions || seen.Skills {
		t.Fatal("The Codex lead's home holds the owner's AGENTS.md or skills.")
	}
	if !slices.Equal(seen.Servers, []string{"lgtm"}) {
		t.Fatalf("The Codex session holds the tool servers %v, want only lgtm.", seen.Servers)
	}
	if len(seen.RunnerKeys) == 0 || !slices.Equal(seen.LgtmKeys, seen.RunnerKeys) {
		t.Fatalf("The server lgtm holds the keys %v, want only the runner's keys %v.", seen.LgtmKeys, seen.RunnerKeys)
	}
	for _, name := range []string{"auth.json", "auth.lock"} {
		target, err := os.Readlink(filepath.Join(seen.CodexHome, name))
		if err != nil || target != filepath.Join(studio.sessionFolder(work), name) {
			t.Fatalf("The agent's %s is not a link to the machine's session folder.", name)
		}
	}

	f.idle(t, lead, "the Codex lead to answer its first prompt")
	f.send(t, lead, "second message of the owner")
	waitFor(t, signInWait, "the Codex lead's answer to the second message", func() bool {
		return hasText(f.thread(t, lead), "answer: second message of the owner")
	})
	f.idle(t, lead, "the Codex lead to finish its second turn")
	if folderDigest(t, filepath.Join(studio.home, ".codex")) != owner {
		t.Fatal("The owner's .codex folder changed during the Codex lead's turns.")
	}
}

// G9. A Codex renewal reaches the server. The stand-in rewrites auth.json through the link, as a
// renewal does. The server's revision of that session rises by one, and the agent is not started
// again (rule 21). A second Codex agent on the same machine reads the renewed document. The logs,
// the threads, the database and the runner's records hold no form of the new tokens. After the
// runner lost its copy of the session, the machine fetches the renewed session from the server.
//
// The design's "reinstall of the runner's state folder" is read as the loss of the runner's own
// copy of the session, with the same machine: a new state folder would be a new machine, which has
// no session of its own (rule 5).
func TestCodexSignInRenewalReachesTheServer(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	session, renewed := codexTokensFor("studio"), codexTokensFor("renewed")
	f.setAccepted(t, session.Access, renewed.Access)
	studio := f.addCodexMachine(t, "Studio")
	work := f.addCodexSignIn(t, "Work")
	f.signInWithDevice(t, work, studio, session)
	if revision, held := f.sessionRevision(t, work, studio.id); !held || revision != 1 {
		t.Fatalf("The server holds the session %v at revision %d, want revision 1.", held, revision)
	}

	studio.mu.Lock()
	studio.renew = renewed.document()
	studio.mu.Unlock()
	first := studio.createCodexLead(t, "codex renewal goal")
	firstStart, _ := studio.latestStart(t, first, 0)
	if seen := studio.seen(t, firstStart); seen.TokenSHA256 != signInDigest(session.Access) {
		t.Fatal("The first Codex lead did not start with the session of the device sign-in.")
	}
	f.idle(t, first, "the first Codex lead to answer its first prompt")
	f.send(t, first, codexRenewText)
	waitFor(t, signInWait, "the first Codex lead to renew its session", func() bool {
		return hasText(f.thread(t, first), "answer: "+codexRenewText)
	})
	data, err := os.ReadFile(filepath.Join(studio.sessionFolder(work), "auth.json"))
	if err != nil || !bytes.Contains(data, []byte(renewed.Access)) {
		t.Fatal("The renewal did not reach the machine's session file through the agent's link.")
	}

	// The runner looks at the session files every 15 seconds.
	waitFor(t, 2*signInWait, "the server's revision of the session to rise", func() bool {
		revision, _ := f.sessionRevision(t, work, studio.id)
		return revision == 2
	})
	if revision, _ := f.sessionRevision(t, work, studio.id); revision != 2 {
		t.Fatalf("The server's revision of the session is %d, want 2.", revision)
	}

	// A second Codex agent on the same machine reads the renewed document.
	studio.mu.Lock()
	studio.renew = nil
	studio.mu.Unlock()
	second := studio.createCodexLead(t, "codex second agent goal")
	secondStart, _ := studio.latestStart(t, second, 0)
	if seen := studio.seen(t, secondStart); !seen.Accepted || seen.TokenSHA256 != signInDigest(renewed.Access) {
		t.Fatal("The second Codex agent did not read the renewed session.")
	}
	f.idle(t, second, "the second Codex lead to answer its first prompt")

	// A renewal that Codex wrote itself restarts no agent (rule 21).
	if studio.startsOf(first) != 1 {
		t.Errorf("The first Codex lead was started %d times, want once: its own renewal restarted it.", studio.startsOf(first))
	}
	for _, item := range f.thread(t, first) {
		if item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED {
			t.Error("The first Codex lead's thread holds a renewal note for a renewal that Codex wrote itself.")
		}
	}

	f.requireNoCodexSecret(t, renewed.secrets(), []*codexMachine{studio}, first, second)

	// The runner loses its copy of the session. The machine fetches the renewed session from the
	// server at its next start.
	studio.run.stop(t)
	if os.RemoveAll(studio.sessionFolder(work)) != nil {
		t.Fatal("Could not remove the runner's copy of the session.")
	}
	studio.run = startRunner(t, studio.opts)
	waitForClient(t, f.page, studio.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	third := studio.createCodexLead(t, "codex after the loss goal")
	thirdStart, _ := studio.latestStart(t, third, 0)
	if seen := studio.seen(t, thirdStart); !seen.Accepted || seen.TokenSHA256 != signInDigest(renewed.Access) {
		t.Fatal("After the loss of its copy, the machine did not fetch the renewed session from the server.")
	}
	data, err = os.ReadFile(filepath.Join(studio.sessionFolder(work), "auth.json"))
	if err != nil || !bytes.Equal(data, renewed.document()) {
		t.Fatal("The machine's new copy of the session is not the renewed document.")
	}
	f.idle(t, third, "the third Codex lead to answer its first prompt")
}
