package runner

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
	for _, kind := range []string{"parent", "directory", "repository", "instructions"} {
		t.Run(kind, func(t *testing.T) {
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
	layout := newSandboxTestLayout(t)
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: "/usr/bin/true"})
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
				config := acpFixtureConfig("default", "local", "medium")
				if start == "initial" {
					script = acpScript{}.open(config)
				} else {
					req.Goal, req.OpeningTurn, req.ResumeSessionId = resumeMessage, resumeOpening, proto.String(acpFixtureSession)
					script = acpResumeScript(acpFields{"sessionCapabilities": acpFields{"resume": acpFields{}}}).expect(acpResumeMethod, nil).reply(acpFields{"configOptions": config})
				}
				f.scriptReported(t, start, script.config("mode", "plan", acpFixtureConfig("plan", "local", "medium")).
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
