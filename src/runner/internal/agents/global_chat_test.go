package agents

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"google.golang.org/protobuf/proto"
)

const testGlobalChatID = "0190a0b0-0000-7000-8000-0000000000cc"

func globalChatRequest() *linkv1.StartAgent {
	return &linkv1.StartAgent{
		GlobalChat: true, ChatId: testGlobalChatID, AgentId: runnerAgent, SignInId: proto.String(signInTestID),
		Harness: claudeHarness, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		RunMode: linkv1.AgentRunMode_AGENT_RUN_MODE_ACP, Goal: runnerGoal,
	}
}

func TestGlobalChatRequiresIsolationBeforeSignIn(t *testing.T) {
	t.Parallel()
	for _, iso := range []*Isolation{nil, NewIsolation(t.Context(), IsolationOptions{StandIn: true})} {
		r := &Runner{opts: Options{Isolation: iso, StateDir: t.TempDir()}}
		for _, id := range []string{"first", "resume"} {
			req := globalChatRequest()
			if id == "resume" {
				req.ResumeSessionId = proto.String(acpFixtureSession)
			}
			l := newLead(runnerAgent, id, runnerRun)
			l.held = true
			if reason := r.prepareStart(t.Context(), l, req, nil); reason != errIsolationUnavailable.Reason() || l.checkout != nil {
				t.Fatalf("unisolated start = %v", reason)
			}
			if _, err := iso.startLaunch(adapterLaunch{}, id, "", "", req); !errors.Is(err, errIsolationUnavailable) {
				t.Fatal("a launch without working isolation was accepted")
			}
		}
	}
}

func TestGlobalChatRejectsRedirectedOrOccupiedScratch(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"parent", "directory", "repository", "instructions"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			state := t.TempDir()
			scratch := globalScratchPath(state, runnerAgent, testGlobalChatID)
			switch kind {
			case "parent":
				if err := os.Symlink(t.TempDir(), filepath.Dir(scratch)); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(filepath.Dir(scratch), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(t.TempDir(), scratch); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.MkdirAll(scratch, 0700); err != nil {
					t.Fatal(err)
				}
				name := map[string]string{"repository": ".git", "instructions": "AGENTS.md"}[kind]
				if err := os.WriteFile(filepath.Join(scratch, name), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := openGlobalScratch(state, runnerAgent, testGlobalChatID); err == nil || got != nil {
				t.Fatal("the runner accepted an unsafe scratch directory")
			}
		})
	}
}

func TestGlobalChatSandboxExcludesOwnerAndRepository(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, RunnerProgram: "/usr/bin/true"})
	iso.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: "/bin/sh", Nested: []string{codexHarness}})
	request := globalChatRequest()
	request.Harness = codexHarness
	scratch, err := openGlobalScratch(layout.state, request.AgentId, request.ChatId)
	if err != nil {
		t.Fatal(err)
	}
	defer scratch.Dir.Close()
	r := &Runner{opts: Options{StateDir: layout.state, SignIns: &signInFetcherDouble{reply: codexSessionReply(codexTestSession("synthetic"), 1)}}}
	signIn, err := r.leadSignIn(t.Context(), newLead(request.AgentId, runnerStart, runnerRun), request)
	if err != nil {
		t.Fatal(err)
	}
	if signIn.Home == filepath.Join(layout.state, harnessHomesName, request.AgentId) {
		t.Fatal("reused a repository agent home")
	}
	launch, err := iso.startLaunch(adapterLaunch{Program: "/usr/bin/true", Harness: codexHarness, Members: map[string][32]byte{"/usr/bin/true": {1}}, SignIn: &signIn}, runnerStart, scratch.Path, "", request)
	if err != nil {
		t.Fatal(err)
	}
	ownerPath := filepath.Join(layout.home, "checkout")
	if err := os.MkdirAll(ownerPath, 0700); err != nil {
		t.Fatal(err)
	}
	ssh := filepath.Join(layout.home, ".ssh")
	if err := os.MkdirAll(ssh, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sandbox.Folder(layout.state), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{sandbox.GitConfigFile(layout.state), filepath.Join(ssh, "known_hosts")} {
		if err := os.WriteFile(name, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env, ok := guardEnvironment([]string{"PATH=" + ownerPath, "SSH_AUTH_SOCK=" + ssh, "EXAMPLE_SECRET=private", AgentEnvironmentVariable + "=SSH_AUTH_SOCK EXAMPLE_SECRET"}, launch)
	if !ok || environmentValue(env, "EXAMPLE_SECRET") != "" || environmentValue(env, "SSH_AUTH_SOCK") != "" || environmentValue(env, "PATH") != "/usr/bin:/bin" || !strings.Contains(environmentValue(env, "CODEX_CONFIG"), `"shell_tool":false`) {
		t.Fatal("unexpected global chat environment")
	}
	_, plan, err := sandboxCommand(launch, env, scratch.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if plan.HomeFolder != filepath.Join(plan.TempFolder, "home") {
		t.Fatal("general home is not temporary")
	}
	var readOnly, account bool
	for _, row := range plan.Rows {
		if row.Kind == sandbox.RowBindFD && row.Target == scratch.Path {
			readOnly = !row.Writable
		}
		if row.Source == signIn.CodexSession {
			account = true
		}
		if row.Kind != sandbox.RowBind {
			continue
		}
		for _, secret := range []string{ssh, ownerPath, sandbox.GitConfigFile(layout.state), filepath.Join(layout.state, harnessHomesName, request.AgentId), "/opt", "/usr/local", "/etc/shadow"} {
			if within(secret, row.Source) || within(row.Source, secret) {
				t.Errorf("mount %q exposes %q", row.Source, secret)
			}
		}
	}
	if !readOnly || !account {
		t.Fatal("missing read-only scratch or managed sign-in")
	}
	if err := os.WriteFile(filepath.Join(scratch.Path, ".git"), []byte("planted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, unsafe, err := sandboxCommand(launch, env, scratch.Dir); err == nil {
		unsafe.Close()
		t.Fatal("the guard accepted a changed scratch")
	}
}

// Serial: it reopens a runner and recovers it, and recovery must confirm that its process groups
// exited; a sibling test's fork can hold the group's lease past the recovery wait.
func TestGlobalChatLaunchAndResume(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the fixture uses Linux bubblewrap")
	}
	requireIsolationTestGuardState(t, t.TempDir())
	program, ok := sandbox.Choose("")
	if !ok {
		t.Skip("no trusted system sandbox")
	}
	build := buildACPFixture(t)
	for _, kept := range []bool{false, true} {
		name := map[bool]string{false: "direct", true: "keeper"}[kept]
		t.Run(name, func(t *testing.T) {
			fetcher := &signInFetcherDouble{}
			home := t.TempDir()

			f := newRunnerFixture(t, build, 1, func(opts *Options) {
				opts.Keepers, opts.SignIns = kept, fetcher
				opts.Env = append(opts.Env, "EXAMPLE_SECRET=private", AgentEnvironmentVariable+"=EXAMPLE_SECRET")
				opts.Isolation = NewIsolation(t.Context(), IsolationOptions{StateFolder: opts.StateDir, Home: home})
				opts.Isolation.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program})
			})
			if kept {
				t.Cleanup(func() { EndAgentsMain(f.root) })
			}
			scratch := globalScratchPath(f.root, runnerAgent, testGlobalChatID)
			for _, start := range []string{"initial", "resumed"} {
				req := globalChatRequest()
				var script acpScript
				config := acpFixtureConfig("plan", "local", "medium")
				if start == "initial" {
					script = acpScript{}.open(config)
				} else {
					req.Goal, req.OpeningTurn, req.ResumeSessionId = resumeMessage, resumeOpening, proto.String(acpFixtureSession)
					script = acpResumeScript(acpFields{"sessionCapabilities": acpFields{"resume": acpFields{}}}).expect(acpResumeMethod, nil).reply(acpFields{"configOptions": config})
				}
				f.scriptReported(t, start, script.config("mode", "default", acpFixtureConfig("default", "local", "medium")).
					turn(req.Goal).startReport(acpFixtureSession, runnerCleanReport(scratch)).
					permission(83, "test", []acpFields{acpPermissionOption("allow", "allow_once"), acpPermissionOption("no", "reject_once")}).permissionReply("").
					reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
				// The offline adapter reads its scenario as a checked runtime file.
				scenario := f.launch[start].Args[0]
				data, err := os.ReadFile(scenario)
				if err != nil {
					t.Fatal(err)
				}
				f.launch[start].Members[scenario] = sha256.Sum256(data)
				out, err := f.runner.Start(f.ctx, start, req, nil)
				if out != runnerDone || err != nil {
					t.Fatalf("%s = %v, %v, events %v", start, out, err, f.reports.snapshot())
				}
				end := f.waitReport(t, func(e *linkv1.Event) bool { return e.GetTurnEnded().GetStartId() == start }).GetTurnEnded()
				if end.GetOutcome() != runnerFinished || end.GetRunId() != f.opts.RunID || end.GetTurn() != max(1, req.OpeningTurn) {
					t.Fatalf("unexpected terminal report: %v", end)
				}
				row, err := readGuardJournal(f.runner.journalPath(start))
				if err != nil || row.CheckoutPath != scratch || row.GitIdentity != nil || row.GlobalChatID != req.ChatId || row.kept() != kept {
					t.Fatal("incorrect global chat journal")
				}
				if kept && start == "initial" {
					f.reopen(t)
				}
				f.admit(t, &linkv1.Command{Id: "raise-" + start, Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{AgentId: runnerAgent, StartId: start, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}}}, nil).require(t, runnerFail)
				file := attachmentOf(1, "file.txt", "text/plain", linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, []byte("synthetic"))
				prompt := &linkv1.Prompt{AgentId: runnerAgent, StartId: start, Turn: 19, Attachments: []*linkv1.MessageAttachment{file}}
				f.admit(t, &linkv1.Command{Id: "attachment-" + start, Action: &linkv1.Command_Prompt{Prompt: prompt}}, nil).require(t, runnerFail)
				f.stop(t, runnerAgent, start).require(t, runnerDone)
				if _, err := os.Lstat(scratch); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("scratch remained after stop: %v", err)
				}
			}
			if len(fetcher.requests()) != 2 {
				t.Fatal("the resume did not fetch the managed sign-in again")
			}
			f.requireSafeRelease(t)
		})
	}
}

func TestGlobalChatExpiredBeforeAdmission(t *testing.T) {
	t.Parallel()
	layout := newSandboxTestLayout(t)
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home})
	iso.record(sandbox.Result{State: sandbox.StateWorks, Program: "/bin/sh", Kind: sandbox.KindBubblewrap})
	r := &Runner{opts: Options{StateDir: layout.state, Isolation: iso}}
	req := globalChatRequest()
	l := newLead(req.AgentId, runnerStart, runnerRun)
	l.held = true
	if got := r.prepareStart(t.Context(), l, req, func() bool { return false }); got != 0 || l.checkout != nil {
		t.Fatalf("expired start = %v", got)
	}
	if _, err := os.Lstat(globalScratchPath(layout.state, req.AgentId, req.ChatId)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired start left scratch behind")
	}
}

func TestGlobalChatCannotChangeScopeAtHandover(t *testing.T) {
	t.Parallel()
	start := globalChatRequest()
	record := guardJournal{AgentID: start.AgentId, GlobalChatID: start.ChatId}
	if !record.matchesChatScope(start) {
		t.Fatal("same conversation was refused")
	}
	for _, change := range []func(*linkv1.StartAgent){
		func(s *linkv1.StartAgent) { s.GlobalChat = false },
		func(s *linkv1.StartAgent) { s.ChatId = signInTestAgent },
		func(s *linkv1.StartAgent) { s.AgentId = signInTestAgent },
		func(s *linkv1.StartAgent) { s.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS },
	} {
		bad := proto.CloneOf(start)
		change(bad)
		if record.matchesChatScope(bad) {
			t.Fatal("keeper accepted a scope change")
		}
	}
	if (guardJournal{AgentID: start.AgentId}).matchesChatScope(start) {
		t.Fatal("a repository start became global")
	}
}

// architectureChatRequest is the start of the dedicated Architecture agent: a global chat with the
// Architecture tool set and nothing else.
func architectureChatRequest() *linkv1.StartAgent {
	request := globalChatRequest()
	request.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
	return withTools(request)
}

// TestArchitectureChatStartValidation checks the one relaxation of a global chat's start (decision
// of 2026-12-15): the Architecture tool set is accepted. Every other tool set is refused, and so
// is every change that would give the agent a folder, a level above read-only or a terminal.
func TestArchitectureChatStartValidation(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{claudeHarness, codexHarness} {
		request := architectureChatRequest()
		request.Harness = harness
		if !ValidGlobalChatStart(request) || !architectureStart(request) {
			t.Fatalf("the Architecture start on %s was refused", harness)
		}
	}
	for number := range linkv1.AgentToolSet_name {
		set := linkv1.AgentToolSet(number)
		request := globalChatRequest()
		request.ToolSet = set
		want := set == linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED || set == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
		if got := ValidGlobalChatStart(request); got != want {
			t.Errorf("a global chat with the tool set %s is accepted %t, want %t", set, got, want)
		}
	}
	// A tool set that the contract does not know yet is refused too.
	unknown := globalChatRequest()
	unknown.ToolSet = linkv1.AgentToolSet(99)
	if ValidGlobalChatStart(unknown) {
		t.Error("a global chat with an unknown tool set was accepted")
	}
	for name, change := range map[string]func(*linkv1.StartAgent){
		"not a global chat":  func(s *linkv1.StartAgent) { s.GlobalChat = false },
		"a folder":           func(s *linkv1.StartAgent) { s.ResolvedPath = "/fixture/checkout" },
		"a folder target":    func(s *linkv1.StartAgent) { s.FolderTarget = &linkv1.FolderTarget{} },
		"a read-only folder": func(s *linkv1.StartAgent) { s.ReadOnlyFolders = []string{"/fixture/checkout"} },
		"a first commit":     func(s *linkv1.StartAgent) { s.FirstCommit = proto.String("0123456789abcdef") },
		"a worktree":         func(s *linkv1.StartAgent) { s.WorktreeBranch = proto.String("branch") },
		"a kept checkout":    func(s *linkv1.StartAgent) { s.KeepCheckout = true },
		"a shared claim":     func(s *linkv1.StartAgent) { s.SharedClaimAgentId = proto.String(signInTestAgent) },
		"editing": func(s *linkv1.StartAgent) {
			s.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
		},
		"full access":         func(s *linkv1.StartAgent) { s.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS },
		"a terminal":          func(s *linkv1.StartAgent) { s.TerminalId = proto.String("terminal") },
		"the interactive run": func(s *linkv1.StartAgent) { s.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE },
		"another harness":     func(s *linkv1.StartAgent) { s.Harness = cursorHarness },
		"a Git identity":      func(s *linkv1.StartAgent) { s.GitIdentity = &linkv1.GitIdentity{} },
		"agent files":         func(s *linkv1.StartAgent) { s.FilesSha256 = []byte{1} },
		"instructions":        func(s *linkv1.StartAgent) { s.InstructionsSha256 = []byte{1} },
		"repository files":    func(s *linkv1.StartAgent) { s.ApprovedRepositoryFiles = [][]byte{{1}} },
		"a promotion":         func(s *linkv1.StartAgent) { s.PromotionSourceAgentId = signInTestAgent },
		"no sign-in":          func(s *linkv1.StartAgent) { s.SignInId = nil },
		"no chat":             func(s *linkv1.StartAgent) { s.ChatId = "" },
	} {
		request := architectureChatRequest()
		change(request)
		if ValidGlobalChatStart(request) {
			t.Errorf("the Architecture start was accepted with %s", name)
		}
	}
	// The set belongs to a global chat alone: a start in a checkout that names it is no
	// Architecture start, and it gets no tools from the set.
	repository := &linkv1.StartAgent{AgentId: runnerAgent, Harness: claudeHarness, ResolvedPath: "/fixture/checkout",
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE}
	if architectureStart(repository) {
		t.Error("a start in a checkout counts as the Architecture agent's")
	}
}

// TestArchitectureChatKeepsScopeAtHandover checks that a replayed start or a handover cannot give
// an ordinary global chat the Architecture tools, and cannot take them from the dedicated agent.
func TestArchitectureChatKeepsScopeAtHandover(t *testing.T) {
	t.Parallel()
	plain, architecture := globalChatRequest(), architectureChatRequest()
	plainRecord := guardJournal{AgentID: plain.AgentId, GlobalChatID: plain.ChatId}
	architectureRecord := guardJournal{AgentID: plain.AgentId, GlobalChatID: plain.ChatId, ArchitectureTools: true}
	if !plainRecord.matchesChatScope(plain) || !architectureRecord.matchesChatScope(architecture) {
		t.Fatal("the same scope was refused")
	}
	if plainRecord.matchesChatScope(architecture) {
		t.Fatal("a global chat gained the Architecture tools at a handover")
	}
	if architectureRecord.matchesChatScope(plain) {
		t.Fatal("the Architecture agent lost its scope at a handover")
	}
	if (guardJournal{AgentID: plain.AgentId, ArchitectureTools: true}).matchesChatScope(&linkv1.StartAgent{AgentId: plain.AgentId}) {
		t.Fatal("a repository start carried the Architecture mark")
	}
	data, err := json.Marshal(architectureRecord)
	if err != nil {
		t.Fatal(err)
	}
	var read guardJournal
	if err := json.Unmarshal(data, &read); err != nil || !read.ArchitectureTools {
		t.Fatal("the journal does not keep the Architecture mark")
	}
}

// TestArchitectureChatGuardLaunch checks the guard's view of the launch. A global chat has no tool
// server. The dedicated Architecture agent's chat has exactly the tool server of its start: the
// runner program in the role tools on the socket that the sandbox shows.
func TestArchitectureChatGuardLaunch(t *testing.T) {
	t.Parallel()
	if !nativeAgentExecution {
		t.Skip("The runner builds launch plans inside the Linux worker on Windows.")
	}
	const program, client, socket = "/fixture/sandbox", "/fixture/lgtm-runner", "/fixture/k/t.sock"
	ticket := strings.Repeat("ab", toolsSecretBytes)
	plain := func() adapterLaunch {
		return adapterLaunch{Program: "/bin/sh", Harness: claudeHarness, Members: map[string][32]byte{program: {}},
			Sandbox: &sandboxLaunch{Program: program, GlobalChat: true, StateFolder: "/fixture/state", Home: "/fixture/home",
				AgentFolder: "/fixture/state/chat-scratch/one", StartID: "start"}}
	}
	architecture := func() adapterLaunch {
		launch := plain()
		launch.Tools = &acpToolServer{Command: client, Args: []string{ToolsRole, socket}, Ticket: ticket}
		launch.Sandbox.ArchitectureTools, launch.Sandbox.RunnerProgram, launch.Sandbox.ToolSocket = true, client, socket
		return launch
	}
	if !validSandboxLaunch(plain()) || !validSandboxLaunch(architecture()) {
		t.Fatal("the guard refused a correct launch")
	}
	// The launch crosses to the guard as JSON, and the mark must cross with it.
	data, err := json.Marshal(architecture())
	if err != nil {
		t.Fatal(err)
	}
	var received adapterLaunch
	if err := json.Unmarshal(data, &received); err != nil || !received.Sandbox.ArchitectureTools || !validSandboxLaunch(received) {
		t.Fatal("the guard refused the launch that it received")
	}
	for name, change := range map[string]func(*adapterLaunch){
		"tools without the mark":      func(l *adapterLaunch) { l.Sandbox.ArchitectureTools = false },
		"a socket without the mark":   func(l *adapterLaunch) { l.Sandbox.ArchitectureTools, l.Tools = false, nil },
		"the mark without tools":      func(l *adapterLaunch) { l.Tools = nil },
		"the mark without the socket": func(l *adapterLaunch) { l.Sandbox.ToolSocket = "" },
		"another program":             func(l *adapterLaunch) { l.Tools.Command = "/bin/sh" },
		"another role":                func(l *adapterLaunch) { l.Tools.Args = []string{"client", socket} },
		"another socket":              func(l *adapterLaunch) { l.Tools.Args = []string{ToolsRole, "/fixture/other.sock"} },
		"a further argument":          func(l *adapterLaunch) { l.Tools.Args = append(l.Tools.Args, "--extra") },
		"no ticket":                   func(l *adapterLaunch) { l.Tools.Ticket = "" },
		"another harness":             func(l *adapterLaunch) { l.Harness = cursorHarness },
		"the mark outside a chat":     func(l *adapterLaunch) { l.Sandbox.GlobalChat = false },
		"a Git folder":                func(l *adapterLaunch) { l.Sandbox.GitFolder = "/fixture/checkout/.git" },
		"a read-only folder":          func(l *adapterLaunch) { l.Sandbox.ReadOnlyFolders = []string{"/fixture/checkout"} },
		"attachments":                 func(l *adapterLaunch) { l.Sandbox.AttachmentsFolder = "/fixture/state/attachments/one" },
		"a hook socket":               func(l *adapterLaunch) { l.Sandbox.HookSocket = "/fixture/k/h.sock" },
		"an agent home":               func(l *adapterLaunch) { l.Sandbox.AgentID = runnerAgent },
		"a registry agent":            func(l *adapterLaunch) { l.Registry = true },
	} {
		launch := architecture()
		change(&launch)
		if validSandboxLaunch(launch) {
			t.Errorf("the guard accepted %s", name)
		}
	}
	// An ordinary global chat still gets no tool server and no runner program for one.
	for name, change := range map[string]func(*adapterLaunch){
		"a tool server": func(l *adapterLaunch) {
			l.Tools = &acpToolServer{Command: client, Args: []string{ToolsRole, socket}, Ticket: ticket}
		},
		"a tool socket": func(l *adapterLaunch) { l.Sandbox.ToolSocket = socket },
	} {
		launch := plain()
		change(&launch)
		if validSandboxLaunch(launch) {
			t.Errorf("the guard accepted a global chat with %s", name)
		}
	}

	// The environment of the Architecture chat is a global chat's, plus the ticket of its tools.
	env, ok := guardEnvironment([]string{"PATH=/owner/bin", "EXAMPLE_SECRET=private", "LGTM_TOOLS_TICKET=old"}, architecture())
	if !ok || environmentValue(env, "EXAMPLE_SECRET") != "" || environmentValue(env, "PATH") != "/usr/bin:/bin" ||
		environmentValue(env, toolsTicketVariable) != ticket {
		t.Fatalf("unexpected environment of the Architecture chat: %q", env)
	}
	if env, ok := guardEnvironment([]string{"PATH=/owner/bin", "LGTM_TOOLS_TICKET=old"}, plain()); !ok || environmentValue(env, toolsTicketVariable) != "" {
		t.Fatal("an ordinary global chat received a tool ticket")
	}

	// Codex gets the tool server, and its shell, its search and its other agents stay off.
	var config struct {
		Features map[string]bool           `json:"features"`
		Search   string                    `json:"web_search"`
		Servers  map[string]map[string]any `json:"mcp_servers"`
	}
	if err := json.Unmarshal([]byte(codexLaunchConfig(architecture().Tools, true)), &config); err != nil {
		t.Fatal(err)
	}
	if config.Features["shell_tool"] || config.Features["unified_exec"] || config.Features["multi_agent"] || config.Search != "disabled" ||
		len(config.Servers) != 1 || config.Servers[toolsServerName]["command"] != client {
		t.Fatalf("unexpected Codex configuration of the Architecture chat: %+v", config)
	}
	if err := json.Unmarshal([]byte(codexLaunchConfig(nil, true)), &config); err != nil {
		t.Fatal(err)
	}
}

// TestArchitectureChatLaunch starts the dedicated Architecture agent's chat through the whole
// runner, directly and in a keeper: the start is admitted, its tool server is granted, the guard
// accepts the launch, and the system sandbox shows the tool socket to the read-only chat.
func TestArchitectureChatLaunch(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the fixture uses Linux bubblewrap")
	}
	requireIsolationTestGuardState(t, t.TempDir())
	program, ok := sandbox.Choose("")
	if !ok {
		t.Skip("no trusted system sandbox")
	}
	build := buildACPFixture(t)
	for _, kept := range []bool{false, true} {
		name := map[bool]string{false: "direct", true: "keeper"}[kept]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fetcher := &signInFetcherDouble{}
			home := t.TempDir()
			f := newRunnerFixture(t, build, 1, func(opts *Options) {
				opts.Keepers, opts.SignIns = kept, fetcher
				opts.toolsSocket = shortRunnerSocket(t)
				opts.Isolation = NewIsolation(t.Context(), IsolationOptions{StateFolder: opts.StateDir, Home: home})
				opts.Isolation.record(sandbox.Result{Kind: sandbox.KindBubblewrap, State: sandbox.StateWorks, Program: program})
			})
			if kept {
				t.Cleanup(func() { EndAgentsMain(f.root) })
			}
			const start = "architecture"
			req := architectureChatRequest()
			scratch := globalScratchPath(f.root, runnerAgent, testGlobalChatID)
			config := acpFixtureConfig("plan", "local", "medium")
			f.scriptReported(t, start, acpScript{}.open(config).config("mode", "default", acpFixtureConfig("default", "local", "medium")).
				turn(req.Goal).startReport(acpFixtureSession, runnerCleanReport(scratch)).
				reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
			scenario := f.launch[start].Args[0]
			data, err := os.ReadFile(scenario)
			if err != nil {
				t.Fatal(err)
			}
			f.launch[start].Members[scenario] = sha256.Sum256(data)
			out, err := f.runner.Start(f.ctx, start, req, nil)
			if out != runnerDone || err != nil {
				t.Fatalf("the Architecture start = %v, %v, events %v", out, err, f.reports.snapshot())
			}
			end := f.waitReport(t, func(e *linkv1.Event) bool { return e.GetTurnEnded().GetStartId() == start }).GetTurnEnded()
			if end.GetOutcome() != runnerFinished {
				t.Fatalf("unexpected terminal report: %v", end)
			}
			row, err := readGuardJournal(f.runner.journalPath(start))
			if err != nil || row.CheckoutPath != scratch || row.GlobalChatID != req.ChatId || !row.ArchitectureTools || row.kept() != kept {
				t.Fatalf("incorrect journal of the Architecture chat: %+v (%v)", row, err)
			}
			// The level of the chat cannot be raised, as for every global chat.
			f.admit(t, &linkv1.Command{Id: "raise", Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{AgentId: runnerAgent, StartId: start, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}}}, nil).require(t, runnerFail)
			f.stop(t, runnerAgent, start).require(t, runnerDone)
			f.requireSafeRelease(t)
		})
	}
}
