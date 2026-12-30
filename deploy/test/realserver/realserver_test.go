package realserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	// password is the website password of the server. The spec reads it from LGTM_REAL_SERVER_PASSWORD.
	password = "real server browser password"
	// machineName is the name with which the owner approved the machine.
	machineName = "Browser machine"
	// adapterVersion and defaultModel are what the stand-in reports, as in the paired checks.
	adapterVersion = "fixture-1.0"
	defaultModel   = "claude-opus-5-5"
	// settle bounds each wait of the set-up. The host may be loaded by other tests.
	settle = 90 * time.Second
	// specLimit bounds one run of Playwright.
	specLimit = 12 * time.Minute
)

func TestMain(m *testing.M) {
	flag.Parse()
	usePrivateTempFolder()
	os.Exit(m.Run())
}

// usePrivateTempFolder moves the temporary folders of this process out of the shared temporary
// folder, as TestMain of src/server/integration/link does. The runner's scan runs a scripted harness only when no
// folder above it holds a .git entry and no other account can write those folders, and other
// programs leave such entries in the shared /tmp. The user's runtime folder, or else the user's
// cache folder, is written by this user only. Its short name also keeps the runner's socket paths
// below the limit of 107 bytes.
func usePrivateTempFolder() {
	parents := []string{os.Getenv("XDG_RUNTIME_DIR")}
	if cache, err := os.UserCacheDir(); err == nil {
		parents = append(parents, cache)
	}
	for _, parent := range parents {
		if info, err := os.Stat(parent); filepath.IsAbs(parent) && err == nil && info.IsDir() {
			_ = os.Setenv("TMPDIR", parent)
			_ = os.Setenv("GOTMPDIR", parent)
			return
		}
	}
}

// TestRealServerBrowser runs each spec of LGTM_REAL_SERVER_SPECS against a stack of its own. Each
// spec waits for the stand-in, the runner and the server, so one run takes a minute or more.
func TestRealServerBrowser(t *testing.T) {
	// Serial. The browser cases share the output directory and browser installation.
	site, hasSite := os.LookupEnv("LGTM_REAL_SERVER_SITE")
	selection, hasSpecs := os.LookupEnv("LGTM_REAL_SERVER_SPECS")
	if !hasSite && !hasSpecs {
		t.Skip("Run deploy/test/browser-real-server.sh.")
	}
	specs := strings.Fields(selection)
	if site == "" || len(specs) == 0 || os.Getenv("LGTM_TEST_POSTGRES") == "" {
		t.Fatal("The browser run requires a built website, selected specs and a disposable PostgreSQL database.")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal("Could not find the root of the repository.")
	}
	built := buildTools(t, root)
	for _, spec := range specs {
		t.Run(strings.TrimSuffix(filepath.Base(spec), ".spec.ts"), func(t *testing.T) {
			// Serial. The browser cases share the output directory and browser installation.
			s := startStack(t, built, site, filepath.Base(spec))
			if filepath.Base(spec) == "rest-gap-views.spec.ts" {
				s.prepareRestGapViews(t)
			}
			s.runSpec(t, root, spec)
		})
	}
}

// tools are the programs that every stack shares: the real runner as the helper of its agents, and
// the stand-in as their adapter.
type tools struct {
	helper, standIn string
	digest          [32]byte
}

// buildTools builds the runner and the stand-in from their sources, as the paired checks do.
func buildTools(t *testing.T, root string) tools {
	t.Helper()
	dir := t.TempDir()
	built := tools{helper: filepath.Join(dir, "lgtm-runner"), standIn: filepath.Join(dir, "stand-in")}
	for _, target := range []struct{ output, source string }{
		{built.helper, "./src/runner/cmd/lgtm-runner"}, {built.standIn, "./src/server/integration/link/testdata/stand-in"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", target.output, target.source)
		build.Dir = root
		build.Env = append(os.Environ(), "GOPROXY=off")
		output, err := build.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("Could not build %s: %v. %s", target.source, err, output)
		}
	}
	body, err := os.ReadFile(built.standIn)
	if err != nil {
		t.Fatal("Could not read the stand-in for its digest.")
	}
	built.digest = sha256.Sum256(body)
	return built
}

// stack is one server, its database, one approved machine with a repository, and the website.
type stack struct {
	server       *servertest.Server
	page         lgtmv1connect.RunnerServiceClient
	projects     lgtmv1connect.ProjectServiceClient
	agents       lgtmv1connect.AgentServiceClient
	runnerCancel context.CancelFunc
	machineID    string
	scripts      string
	markers      string
	socket       string
	port         int
	logs         []string
	codex        bool
	models       bool
	review       bool
	desktop      bool

	checkout     string
	repositoryID string
	adapter      string

	mu     sync.Mutex
	plan   map[string]any
	starts []string
	// agentOf names the agent of each start.
	agentOf map[string]string
}

func startStack(t *testing.T, built tools, site, spec string) *stack {
	return startWithServer(t, built, site, spec, nil)
}

func startWithServer(t *testing.T, built tools, site, spec string, candidate *servertest.Server) *stack {
	codex, models := spec == codexDeviceSpec, spec == "models.spec.ts"
	review := spec == "import-acceptance.spec.ts"
	// The Architecture spec runs on the profile of the desktop installation: SQLite, the keys of
	// the user, and the local enrollment of its own client (architecture_test.go).
	desktop := spec == architectureSpec
	t.Helper()
	logs := t.TempDir()
	serverLog := openLog(t, filepath.Join(logs, "server.log"))
	runnerLog := openLog(t, filepath.Join(logs, "runner.log"))
	s := &stack{logs: []string{serverLog.Name(), runnerLog.Name()}, codex: codex, models: models, review: review, desktop: desktop, agentOf: map[string]string{}, adapter: built.standIn}
	options := servertest.Options{Local: desktop, Password: password, Log: serverLog}
	if desktop {
		// The runner reads the script of a global chat when it resolves the launch, before the
		// checkpoint of the guard's spawn. The script is therefore written before each command
		// leaves the server, named by the command, which is the start (architecture_test.go).
		options.LinkSeams.BeforeCommandSend = s.scriptBeforeSend
	}
	if candidate == nil {
		s.server = servertest.Start(t, options)
	} else {
		s.server = candidate
	}
	s.page = s.server.Clients(t)
	signedIn := *s.server.HTTPClient
	signedIn.Timeout = 35 * time.Second
	s.projects = lgtmv1connect.NewProjectServiceClient(&signedIn, s.server.URL)
	s.agents = lgtmv1connect.NewAgentServiceClient(&signedIn, s.server.URL)
	address, err := url.Parse(s.server.URL)
	if err != nil {
		t.Fatal("The server's address is not an address.")
	}
	s.port, err = strconv.Atoi(address.Port())
	if err != nil || slices.Contains([]int{8787, 8788, 8443}, s.port) {
		t.Fatalf("The server listens on %q, which is not a free test port.", address.Host)
	}

	home := privateFolder(t, "c")
	s.scripts, s.markers = filepath.Join(home, "scripts"), filepath.Join(home, "markers")
	for _, dir := range []string{"bin", "scripts", "markers", "repositories"} {
		if os.Mkdir(filepath.Join(home, dir), 0o700) != nil {
			t.Fatal("Could not create a folder of the runner's home.")
		}
	}
	// The runner's scan runs claude --version from the PATH that it is given, which holds only
	// this probe, so no real harness starts.
	probe := "#!/bin/sh\nprintf '%s\\n' '1.0.0 (Claude Code)'\n"
	if os.WriteFile(filepath.Join(home, "bin", "claude"), []byte(probe), 0o700) != nil {
		t.Fatal("Could not install the version probe of the harness.")
	}
	s.writeScript(t, "describe.json", s.config("describe"))
	// A copy of the stand-in plays the companion of Claude Code, through which the runner reads the
	// account and its limits from usage-claude.json.
	standIn, err := os.ReadFile(built.standIn)
	if err != nil || os.WriteFile(filepath.Join(s.scripts, "claude"), standIn, 0o700) != nil {
		t.Fatal("Could not install the companion of the harness.")
	}
	if codex || review {
		s.installCodexDevice(t, home, standIn)
	}
	s.writeScript(t, "usage-claude.json", map[string]any{"email": "owner@example.test", "organization": "organization-fixture",
		"usage": map[string]any{"rate_limits_available": true, "rate_limits": map[string]any{}}})
	signIn := filepath.Join(home, "sign-in.json")
	if os.WriteFile(signIn, []byte("{\"fixture\":\"signed-in\"}\n"), 0o600) != nil {
		t.Fatal("Could not write the synthetic sign-in file.")
	}

	opts := runnertest.Options{
		StateDir: filepath.Join(home, "state"),
		Version:  "0.0.0-realserver",
		Stderr:   runnerLog,
		Getenv: func(name string) string {
			switch name {
			case "HOME":
				return home
			case "PATH":
				return filepath.Join(home, "bin")
			}
			return ""
		},
		ReconnectDelays: []time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1500 * time.Millisecond},
	}
	joinToken := ""
	if desktop || candidate != nil && candidate.Environment()["LGTM_SERVER_PROFILE"] == "local" {
		// The desktop enrolls its own client with the local join token.
		joinToken = s.server.LocalJoinToken(t)
	} else {
		token, err := s.page.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
		if err != nil {
			t.Fatal("Could not issue an enrollment token.")
		}
		joinToken = token.Msg.GetToken()
	}
	joining, cancelJoin := context.WithTimeout(t.Context(), settle)
	err = runnertest.Join(joining, opts, s.server.URL, joinToken)
	cancelJoin()
	if err != nil {
		t.Fatalf("The runner did not join the server: %v. See %s.", err, runnerLog.Name())
	}
	s.machineID = readMachineID(t, opts.StateDir)
	limit := 4
	if review {
		limit = 5 // The survey, the import lead, the team and two independent reviewers.
	}
	settings, _ := json.Marshal(map[string]any{"version": 1, "repositories_folder": filepath.Join(home, "repositories"), "agent_limit": limit})
	if os.WriteFile(filepath.Join(opts.StateDir, "settings.json"), settings, 0o600) != nil {
		t.Fatal("Could not write the runner's settings.")
	}
	opts.Runner = &runnertest.RunnerFixture{
		HelperExecutable: built.helper, AdapterPath: built.standIn, AdapterSHA256: built.digest,
		ScriptDirectory: s.scripts, SignInPath: signIn, BufferBytes: 1 << 20, Checkpoint: s.checkpoint,
	}
	if desktop {
		// The dedicated Architecture agent is a global chat, which starts only inside a sandbox. A
		// sandboxed fixture keeps its scripts folder beside the adapter, so that the runner checks
		// each script as a file of the launch.
		opts.Runner.Bubblewrap = bubblewrap(t)
		opts.Runner.AdapterPath = filepath.Join(filepath.Dir(s.scripts), "stand-in")
		if os.WriteFile(opts.Runner.AdapterPath, standIn, 0o700) != nil {
			t.Fatal("Could not place the stand-in beside its scripts.")
		}
		s.adapter = opts.Runner.AdapterPath
	}
	if _, err := s.page.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{Id: s.machineID, Name: machineName})); err != nil {
		t.Fatal("The server did not approve the machine.")
	}
	s.runRunner(t, opts)
	s.waitOnline(t)
	s.addRepository(t, spec == "import-inventory.spec.ts", spec == "import-options.spec.ts", desktop,
		spec == "import-direct.spec.ts" || spec == "import-options.spec.ts")
	// A terminal login is not a credential that Studio can put in an agent's private home.
	// The device-sign-in spec exercises account setup itself.
	if !codex {
		signIns := lgtmv1connect.NewSignInServiceClient(&signedIn, s.server.URL)
		request := connect.NewRequest(&webv1.AddSignInRequest{Harness: "claude", Name: "Personal",
			Secret: &webv1.AddSignInRequest_ClaudeToken{ClaudeToken: "browser-fixture-token"}})
		request.Header().Set("Lgtm-Request-Key", requestKey())
		if _, err := signIns.AddSignIn(t.Context(), request); err != nil {
			t.Fatalf("Could not add the fixture's Studio account: %v", err)
		}
		if review {
			other := connect.NewRequest(&webv1.AddSignInRequest{Harness: "codex", Name: "Independent reviewer",
				Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: "browser-fixture-reviewer-key"}})
			other.Header().Set("Lgtm-Request-Key", requestKey())
			if _, err := signIns.AddSignIn(t.Context(), other); err != nil {
				t.Fatalf("Could not add the fixture reviewer: %v", err)
			}
			scan := connect.NewRequest(&webv1.ScanRunnerHarnessesRequest{Id: s.machineID})
			scan.Header().Set("Lgtm-Request-Key", requestKey())
			if _, err := s.page.ScanRunnerHarnesses(t.Context(), scan); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.waitFor(t, "signed-in harness descriptions", func(ctx context.Context) bool {
		watch, err := s.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		ready := func(harness string) bool {
			return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
				return choice.GetRunnerId() == s.machineID && choice.GetHarness() == harness && choice.GetDescription().GetSignedIn() &&
					(codex || choice.GetSignInId() != "")
			})
		}
		return ready("claude") && (!review || ready("codex"))
	})
	if !models && !codex {
		s.server.KeepModelDefaults(t, requestKey())
	}
	if candidate == nil {
		s.serveWebsite(t, site)
	}
	return s
}

func (s *stack) waitOnline(t *testing.T) {
	s.waitFor(t, "the machine to come online", func(ctx context.Context) bool {
		watch, err := s.page.WatchRunners(ctx, connect.NewRequest(&webv1.WatchRunnersRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetRunners(), func(client *webv1.Runner) bool {
			return client.GetId() == s.machineID && client.GetState() == webv1.RunnerState_RUNNER_STATE_ONLINE
		})
	})
}

func openLog(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal("Could not open a log file of the stack.")
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

// privateFolder makes a folder with a short name in the private temporary folder.
func privateFolder(t *testing.T, prefix string) string {
	t.Helper()
	created, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal("Could not create a disposable folder.")
	}
	t.Cleanup(func() { _ = os.RemoveAll(created) })
	resolved, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal("Could not resolve a disposable folder.")
	}
	return resolved
}

func readMachineID(t *testing.T, stateDir string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(stateDir, "identity.json"))
	var identity struct {
		MachineID string `json:"machineId"`
	}
	if err != nil || json.Unmarshal(body, &identity) != nil || identity.MachineID == "" {
		t.Fatal("Could not read the machine's identity.")
	}
	return identity.MachineID
}

// runRunner runs the runner until the test ends, and then ends the agents that it left in keepers.
func (s *stack) runRunner(t *testing.T, opts runnertest.Options) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	s.runnerCancel = cancel
	done := make(chan int, 1)
	go func() { done <- runnertest.Run(ctx, opts) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(settle):
			t.Error("The runner did not stop.")
		}
		if runnertest.EndAgents(opts.StateDir) != 0 {
			t.Error("Could not end the agents that the runner left in keepers.")
		}
	})
}

// addRepository adds a disposable Git checkout of the machine as a repository.
// products adds two source folders, site and legacy, so the scan finds two components
// that a products question can name.
func (s *stack) addRepository(t *testing.T, design, testingOptions, sample, products bool) {
	t.Helper()
	checkout := filepath.Join(privateFolder(t, "r"), "browser-repository")
	s.checkout = checkout
	if sample {
		copySample(t, checkout)
	} else if os.MkdirAll(filepath.Join(checkout, "src"), 0o700) != nil ||
		os.WriteFile(filepath.Join(checkout, "src", "tracked"), []byte("fixture\n"), 0o600) != nil {
		t.Fatal("Could not create the disposable checkout.")
	}
	if products {
		for name, body := range map[string]string{"site/index.ts": "export const site = 1;\n", "legacy/main.go": "package main\n\nfunc main() {}\n"} {
			file := filepath.Join(checkout, name)
			if os.MkdirAll(filepath.Dir(file), 0o700) != nil || os.WriteFile(file, []byte(body), 0o600) != nil {
				t.Fatal("Could not create the product folders.")
			}
		}
	}
	if testingOptions {
		folder := filepath.Join(checkout, ".lgtm")
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "tests.json"), []byte(`{"suites":[{"key":"unit","kind":"go","needs":{"tools":["go>=1.22"]}}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if design {
		if err := os.WriteFile(filepath.Join(checkout, "app.fig"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + checkout, "PATH=" + os.Getenv("PATH")}
	for _, args := range [][]string{
		{"init", "--initial-branch=main"}, {"add", "."},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "Fixture"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = checkout, env
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Could not prepare the disposable checkout: %v. %s", err, output)
		}
	}
	s.waitFor(t, "the machine to add the repository", func(ctx context.Context) bool {
		req := connect.NewRequest(&webv1.AddRepositoryRequest{RunnerId: s.machineID, Path: checkout})
		req.Header().Set("Lgtm-Request-Key", requestKey())
		reply, err := s.projects.AddRepository(ctx, req)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetRepository().GetId() == "" {
			t.Fatalf("The server refused the repository (%s: %v).", connect.CodeOf(err), err)
		}
		s.repositoryID = reply.Msg.GetRepository().GetId()
		return true
	})
}

// waitFor polls a condition with a fresh context for each attempt.
func (s *stack) waitFor(t *testing.T, what string, condition func(context.Context) bool) {
	t.Helper()
	deadline := time.Now().Add(settle)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		ok := condition(ctx)
		cancel()
		if ok {
			return
		}
		if time.Now().After(deadline) || t.Context().Err() != nil {
			s.showLogs(t)
			t.Fatalf("Timed out waiting for %s.", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// showLogs writes the end of each log of the stack into the test's output.
func (s *stack) showLogs(t *testing.T) {
	t.Helper()
	for _, path := range s.logs {
		body, _ := os.ReadFile(path)
		lines := strings.Split(strings.TrimSpace(string(body)), "\n")
		t.Logf("The last lines of %s:\n%s", filepath.Base(path), strings.Join(lines[max(0, len(lines)-40):], "\n"))
	}
}

// requestKey is a fresh request key in the shape of a UUID of version 7.
func requestKey() string {
	var id [16]byte
	binary.BigEndian.PutUint64(id[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// The stand-in's configuration.

// claudeModes are Claude Code's five modes, one for each permission level.
var claudeModes = [][2]string{{"plan", "Plan"}, {"default", "Default"}, {"acceptEdits", "Accept edits"},
	{"auto", "Auto"}, {"bypassPermissions", "Bypass permissions"}}

func selectOption(id, name, category, current string, values [][2]string) map[string]any {
	options := make([]map[string]string, 0, len(values))
	for _, value := range values {
		options = append(options, map[string]string{"value": value[0], "name": value[1]})
	}
	return map[string]any{"id": id, "name": name, "category": category, "type": "select", "currentValue": current, "options": options}
}

// config is the stand-in's configuration of a start: a signed-in Claude Code with all five modes,
// which answers each prompt, and then the fields of the spec's plan.
func (s *stack) config(id string) map[string]any {
	session := "browser-session-" + id
	config := map[string]any{
		"version": adapterVersion, "journal": filepath.Join(s.markers, id+"-journal"), "marks": filepath.Join(s.markers, id+"-"),
		"steering": true, "resume": true, "load": true, "session_id": session, "sessions": []string{session},
		"options": []map[string]any{
			selectOption("mode", "Mode", "mode", "default", claudeModes),
			selectOption("model", "Model", "model", defaultModel, [][2]string{{defaultModel, "Opus"}, {"claude-sonnet-5-5", "Sonnet"}, {"claude-haiku-5-5", "Haiku"}}),
			selectOption("effort", "Effort", "thought_level", "medium", [][2]string{{"low", "Low"}, {"medium", "Medium"}, {"high", "High"}}),
		},
	}
	if s.models {
		config["options"] = []map[string]any{
			selectOption("mode", "Mode", "mode", "default", claudeModes),
			selectOption("model", "Model", "model", "claude-opus-5-5", [][2]string{
				{"claude-opus-5-5", "Opus 5.5"}, {"claude-sonnet-5-5", "Sonnet 5.5"}, {"claude-haiku-5-5", "Haiku 5.5"}, {"provider/preview-v9", "Preview 9"}}),
			selectOption("effort", "Effort", "thought_level", "medium", [][2]string{{"low", "Low"}, {"medium", "Medium"}, {"high", "High"}}),
		}
		config["turns"] = [][]map[string]any{{{"text": "The governed stand-in answered."}}}
	}
	if s.review && id == "describe" {
		config["options"].([]map[string]any)[1] = selectOption("model", "Model", "model", defaultModel, [][2]string{{defaultModel, "Opus"}, {"claude-sonnet-5-5", "Sonnet"}, {"gpt-6.1-sol", "Sol"}})
	}
	if s.desktop {
		// Every start of the desktop's runner runs inside the sandbox, which lets it write no marker
		// outside its own folders. The spec reads the agent's work from the page instead.
		config["journal"], config["marks"] = "", ""
	}
	if id == "describe" {
		config["journal"] = ""
		return config
	}
	if !s.desktop {
		// Each start reports its harness folder when its session opens (agent_files_test.go).
		config["agent_files"] = map[string]any{"report": filepath.Join(s.markers, id+"-files.json")}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A resumed start continues the session of an earlier start of the stack, which the stand-in
	// must know.
	sessions := []string{session}
	for _, earlier := range s.starts {
		sessions = append(sessions, "browser-session-"+earlier)
	}
	config["sessions"] = sessions
	for key, value := range s.plan {
		config[key] = value
	}
	if s.review && config["codex"] == true {
		// The lead receives a notice at the end of the review. Keep the reviewer's
		// prompt separate from the later entries in the lead's journal.
		config["journal"] = filepath.Join(s.markers, id+"-reviewer-journal")
		opts := config["options"].([]map[string]any)
		opts[0] = selectOption("mode", "Mode", "mode", "read-only", [][2]string{{"read-only", "Read-only"}, {"workspace-write", "Workspace access"}, {"agent", "Auto review"}, {"agent-full-access", "Full access"}})
		opts[1] = selectOption("model", "Model", "model", "gpt-6.1-sol", [][2]string{{"gpt-6.1-sol", "Sol"}})
	}
	return config
}

// writeScript replaces a file of the scripts folder at once.
func (s *stack) writeScript(t *testing.T, name string, value any) {
	t.Helper()
	if err := writeJSON(filepath.Join(s.scripts, name), value); err != nil {
		t.Fatalf("Could not write %s of the stand-in.", name)
	}
}

func writeJSON(path string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".next", body, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".next", path)
}

// checkpoint writes the stand-in's configuration of a start before the runner spawns the guard
// that runs it. A start that runs again keeps its configuration.
func (s *stack) checkpoint(_ context.Context, name, agent, start string, _ uint64) error {
	if name != "before-guard-spawn" || start == "" || strings.ContainsAny(start, `/\`) {
		return nil
	}
	path := filepath.Join(s.scripts, start+".json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := writeJSON(path, s.config(start)); err != nil {
		return err
	}
	// The caller of a candidate finds the start of an agent by this file.
	if err := writeJSON(filepath.Join(s.markers, start+"-agent.json"), map[string]string{"agent": agent}); err != nil {
		return err
	}
	s.mu.Lock()
	s.starts = append(s.starts, start)
	s.agentOf[start] = agent
	s.mu.Unlock()
	return nil
}

// The website and the controls of the spec.

// serveWebsite serves on a Unix socket what the stack's web server serves: the server's calls,
// passed on over cleartext HTTP/2, and the built website as static files. Under /.harness/ it
// serves the controls of the spec.
func (s *stack) serveWebsite(t *testing.T, site string) {
	t.Helper()
	mux := s.website(t, site, "")
	s.socket = filepath.Join(privateFolder(t, "w"), "web")
	listener, err := net.Listen("unix", s.socket)
	if err != nil {
		t.Fatal("Could not listen on the website's socket.")
	}
	web := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = web.Serve(listener) }()
	t.Cleanup(func() { _ = web.Close() })
}

// controls are the requests with which a spec plays the parts of the stand-in and of the harness's
// account:
//   - POST /plan takes a JSON object whose fields replace those of every later start's configuration,
//     such as turns.
//   - POST /release?name=N writes the marker N of every start, which a wait action of the stand-in
//     waits for.
//   - GET /record?name=N answers the newest marker file N of any start, such as the record of a
//     permission step, or 404 while none exists.
//   - POST /usage takes the answers of the companion (usage-claude.json) and rescans the machine.
//   - GET /machine answers the machine's identifier.
//   - GET /agent-start, GET /adapter and POST /repository-file serve the checks of agent files
//     (agent_files_test.go).
func (s *stack) controls(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	if s.codex {
		mux.HandleFunc("POST /approve-codex-device", s.approveCodexDevice)
	}
	mux.HandleFunc("POST /plan", func(w http.ResponseWriter, r *http.Request) {
		var plan map[string]any
		if json.NewDecoder(r.Body).Decode(&plan) != nil {
			http.Error(w, "The plan is not a JSON object.", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.plan = plan
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /release", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		if !markerName(name) {
			http.Error(w, "The marker has no valid name.", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		starts := slices.Clone(s.starts)
		s.mu.Unlock()
		for _, start := range starts {
			if writeJSON(filepath.Join(s.markers, start+"-"+name), nil) != nil {
				http.Error(w, "Could not write the marker.", http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// POST /arguments writes the JSON body as the marker of every start that a call's
	// arguments_file names, so a spec can pass on an identifier that it learned later.
	mux.HandleFunc("POST /arguments", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		var arguments map[string]any
		if !markerName(name) || json.NewDecoder(r.Body).Decode(&arguments) != nil {
			http.Error(w, "The arguments need a valid name and a JSON object.", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		starts := slices.Clone(s.starts)
		s.mu.Unlock()
		for _, start := range starts {
			if writeJSON(filepath.Join(s.markers, start+"-"+name), arguments) != nil {
				http.Error(w, "Could not write the arguments.", http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /record", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		if !markerName(name) {
			http.Error(w, "The marker has no valid name.", http.StatusBadRequest)
			return
		}
		matches, _ := filepath.Glob(filepath.Join(s.markers, "*-"+name))
		var newest string
		var at time.Time
		for _, match := range matches {
			if info, err := os.Stat(match); err == nil && info.Mode().IsRegular() && info.ModTime().After(at) {
				newest, at = match, info.ModTime()
			}
		}
		body, err := os.ReadFile(newest)
		if newest == "" || err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("POST /usage", func(w http.ResponseWriter, r *http.Request) {
		var answers map[string]any
		if json.NewDecoder(r.Body).Decode(&answers) != nil || writeJSON(filepath.Join(s.scripts, "usage-claude.json"), answers) != nil {
			http.Error(w, "Could not write the answers of the companion.", http.StatusBadRequest)
			return
		}
		req := connect.NewRequest(&webv1.ScanRunnerHarnessesRequest{Id: s.machineID})
		req.Header().Set("Lgtm-Request-Key", requestKey())
		if _, err := s.page.ScanRunnerHarnesses(r.Context(), req); err != nil {
			http.Error(w, "The server refused the rescan: "+connect.CodeOf(err).String(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.pickerControls(t, mux)
	s.agentFileControls(mux)
	if s.models {
		s.modelControls(t, mux)
	}
	mux.HandleFunc("GET /machine", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id": s.machineID, "name": machineName})
	})
	// GET /repository answers the identifier of the repository that the stack added.
	mux.HandleFunc("GET /repository", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id": s.repositoryID})
	})
	return mux
}

// markerName admits a marker's name without a folder.
func markerName(name string) bool {
	return name != "" && len(name) <= 64 && !strings.ContainsAny(name, `/\*?[`) && name != "." && name != ".."
}

// runSpec runs one spec file with Playwright in a network namespace that holds only loopback.
func (s *stack) runSpec(t *testing.T, root, spec string) {
	t.Helper()
	// LGTM_REAL_SERVER_OUTPUT keeps the traces and screenshots of the run in a folder of the caller.
	output := os.Getenv("LGTM_REAL_SERVER_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(t.Context(), specLimit)
	defer cancel()
	script := `ip link set lo up && exec pnpm exec playwright test --config src/client/ui/playwright.config.ts --reporter=line --workers=1 --output "$0" "$@"`
	cmd := exec.CommandContext(ctx, "unshare", "-rn", "sh", "-c", script, output, spec)
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"LGTM_REAL_SERVER_SOCKET="+s.socket,
		"LGTM_REAL_SERVER_PORT="+strconv.Itoa(s.port),
		"LGTM_REAL_SERVER_PASSWORD="+password,
	)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	t.Logf("Playwright:\n%s", out.String())
	if err != nil {
		s.showLogs(t)
		s.showAgents(t)
		// A folder of the caller also keeps the whole logs of the stack.
		if kept := os.Getenv("LGTM_REAL_SERVER_OUTPUT"); kept != "" {
			for _, path := range s.logs {
				if body, err := os.ReadFile(path); err == nil {
					_ = os.WriteFile(filepath.Join(kept, filepath.Base(path)), body, 0o600)
				}
			}
		}
		t.Fatalf("The spec %s failed against the real server: %v.", spec, err)
	}
}

func (s *stack) website(t *testing.T, site string, cookie string) *http.ServeMux {
	target, err := url.Parse(s.server.URL)
	if err != nil {
		t.Fatal("The server's address is not an address.")
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
		},
		Transport:     &http.Transport{Protocols: &protocols, Proxy: nil},
		FlushInterval: -1,
	}
	if cookie != "" {
		proxy.ModifyResponse = func(res *http.Response) error {
			cookies := res.Cookies()
			res.Header.Del("Set-Cookie")
			for _, c := range cookies {
				if c.Name == "lgtm_session" {
					c.Name = cookie
					res.Header.Add("Set-Cookie", c.String())
				}
			}
			return nil
		}
	}
	files := http.FileServer(http.Dir(site))
	mux := http.NewServeMux()
	if cookie == "" {
		mux.Handle("/.harness/", http.StripPrefix("/.harness", s.controls(t)))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/lgtm.v1.") || strings.HasPrefix(r.URL.Path, "/lgtm.link.v1.") || strings.HasPrefix(r.URL.Path, "/frames/") {
			proxy.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	return mux
}
