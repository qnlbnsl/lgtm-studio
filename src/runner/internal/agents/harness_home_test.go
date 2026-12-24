package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Identifiers and a token of the sign-in tests of stage 2, part 6. The token is planted and holds
// no real secret.
const (
	signInTestID    = "4b1e0c55-2d6f-4a8e-9c1d-1f2e3a4b5c6d"
	signInTestToken = "planted-claude-token-0001"
	signInTestAgent = "0190a0b0-0000-7000-8000-0000000000a1"
	signInTestStart = "0190a0b0-0000-7000-8000-0000000000b1"
)

// signInFetcherDouble stands for the link's caller of GetSignIn.
type signInFetcherDouble struct {
	mu    sync.Mutex
	asked []string
	reply func(string) (*linkv1.GetSignInResponse, error)
}

func (f *signInFetcherDouble) GetSignIn(_ context.Context, id string) (*linkv1.GetSignInResponse, error) {
	f.mu.Lock()
	f.asked = append(f.asked, id)
	reply := f.reply
	f.mu.Unlock()
	if reply == nil {
		return &linkv1.GetSignInResponse{Revision: 1, Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: signInTestToken}}, nil
	}
	return reply(id)
}

func (f *signInFetcherDouble) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func signInEnvValue(env []string, name string) (string, bool) {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// TestGuardTakesSignInNamesOnlyFromTheLaunch checks rule 28: the guard takes CLAUDE_CONFIG_DIR,
// CODEX_HOME and CLAUDE_CODE_OAUTH_TOKEN only from the runner's launch, never from the service's
// environment, not even when the environment declares them.
func TestGuardTakesSignInNamesOnlyFromTheLaunch(t *testing.T) {
	t.Parallel()
	names := []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CODE_OAUTH_TOKEN"}
	source := []string{"PATH=/usr/bin", "HOME=/home/owner",
		"CLAUDE_CONFIG_DIR=/home/owner/.claude", "CODEX_HOME=/home/owner/.codex", "CLAUDE_CODE_OAUTH_TOKEN=service-token",
		AgentEnvironmentVariable + "=" + strings.Join(names, " ")}

	env, ok := guardEnvironment(source, adapterLaunch{})
	if !ok {
		t.Fatal("the guard refused an environment without a sign-in")
	}
	for _, name := range names {
		if value, found := signInEnvValue(env, name); found {
			t.Errorf("the guard took %s=%q from the service's environment", name, value)
		}
	}

	home := "/state/harness-homes/" + signInTestAgent
	launch := adapterLaunch{SignIn: &harnessSignIn{Home: home, ClaudeToken: signInTestToken}}
	env, ok = guardEnvironment(source, launch)
	if !ok {
		t.Fatal("the guard refused the environment of a launch with a sign-in")
	}
	if value, _ := signInEnvValue(env, "CLAUDE_CONFIG_DIR"); value != home {
		t.Errorf("CLAUDE_CONFIG_DIR is %q, want the launch's harness folder", value)
	}
	if value, _ := signInEnvValue(env, "CLAUDE_CODE_OAUTH_TOKEN"); value != signInTestToken {
		t.Errorf("CLAUDE_CODE_OAUTH_TOKEN is %q, want the launch's token", value)
	}
	if _, found := signInEnvValue(env, "CODEX_HOME"); found {
		t.Error("a Claude Code launch received CODEX_HOME")
	}
	for _, name := range names {
		count := 0
		for _, entry := range env {
			if strings.HasPrefix(entry, name+"=") {
				count++
			}
		}
		if count > 1 {
			t.Errorf("the environment names %s %d times", name, count)
		}
	}
	// The guard's leader computes the environment again from the one it was handed.
	again, ok := guardEnvironment(env, launch)
	if !ok || !slices.Equal(again, env) {
		t.Error("the leader's second pass changed the environment of the sign-in")
	}

	codex := adapterLaunch{Harness: codexHarness, SignIn: &harnessSignIn{Home: "/state/harness-homes/codex-agent"}}
	env, ok = guardEnvironment(source, codex)
	if !ok {
		t.Fatal("the guard refused the environment of a Codex launch with a harness folder")
	}
	if value, _ := signInEnvValue(env, "CODEX_HOME"); value != "/state/harness-homes/codex-agent" {
		t.Errorf("CODEX_HOME is %q, want the launch's harness folder", value)
	}
	if _, found := signInEnvValue(env, "CLAUDE_CONFIG_DIR"); found {
		t.Error("a Codex launch received CLAUDE_CONFIG_DIR")
	}

	program := "/opt/adapter"
	members := map[string][32]byte{program: {}}
	for name, bad := range map[string]*harnessSignIn{
		"relative folder":  {Home: "relative/home"},
		"unclean folder":   {Home: "/state/../home"},
		"token with space": {ClaudeToken: "two words"},
		"token too long":   {ClaudeToken: strings.Repeat("a", 4097)},
	} {
		if validGuardLaunch(adapterLaunch{Program: program, Members: members, SignIn: bad}) {
			t.Errorf("the guard accepted a launch with a %s", name)
		}
	}
	if validGuardLaunch(adapterLaunch{Program: program, Members: members, Harness: codexHarness, SignIn: &harnessSignIn{ClaudeToken: signInTestToken}}) {
		t.Error("the guard accepted a Claude Code token in a Codex launch")
	}
	if !validGuardLaunch(adapterLaunch{Program: program, Members: members, SignIn: &harnessSignIn{Home: home, ClaudeToken: signInTestToken}}) {
		t.Error("the guard refused a valid launch with a sign-in")
	}
}

// TestAgentHarnessHomeStaysPerAgent checks rules 22 to 24: each agent gets harness-homes/<agent id>
// in the state folder with mode 0700, the same folder at every start, and the runner writes nothing
// into it.
func TestAgentHarnessHomeStaysPerAgent(t *testing.T) {
	t.Parallel()
	state := claimTestRoot(t)
	home, err := agentHarnessHome(state, signInTestAgent)
	if err != nil {
		t.Fatalf("the agent's harness folder could not be made: %v", err)
	}
	if want := filepath.Join(state, "harness-homes", signInTestAgent); home != want {
		t.Fatalf("the harness folder is %q, want %q", home, want)
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("the harness folder is not a private folder: %v %v", info, err)
	}
	if err := os.WriteFile(filepath.Join(home, "conversation.jsonl"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := agentHarnessHome(state, signInTestAgent)
	if err != nil || again != home {
		t.Fatalf("a second start got %q, %v instead of the same folder", again, err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "conversation.jsonl")); err != nil || string(data) != "kept" {
		t.Fatal("a second start did not keep the agent's conversation")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the runner wrote into the harness folder: %v", entries)
	}
	for _, agent := range []string{"", "..", "../escape", "0190a0b0/0000", "describe-1234", "agent\x00"} {
		if _, err := agentHarnessHome(state, agent); err == nil {
			t.Errorf("the agent %q got a harness folder", agent)
		}
	}
	other := claimTestRoot(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(other, "harness-homes")); err != nil {
		t.Fatal(err)
	}
	if _, err := agentHarnessHome(other, signInTestAgent); err == nil {
		t.Error("a harness folder was made through a link named harness-homes")
	}
}

func signInStartRequest(harness string, signIn *string) *linkv1.StartAgent {
	return &linkv1.StartAgent{
		AgentId: signInTestAgent, Harness: harness, ResolvedPath: "/repo", Goal: "Work.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, SignInId: signIn,
	}
}

func newSignInRunner(t *testing.T, fetcher SignInFetcher) (*Runner, string) {
	t.Helper()
	state := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: state, Limit: 1, RunID: runnerRun, SignIns: fetcher,
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
		Launch: func(_ context.Context, _ string, request *linkv1.StartAgent) (adapterLaunch, error) {
			harness := ""
			if request.GetHarness() == codexHarness {
				harness = codexHarness
			}
			return adapterLaunch{Program: "/opt/adapter", Harness: harness}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stop)
	return r, state
}

// TestStartLaunchCarriesTheFetchedSignIn checks rules 15, 17, 24 and 30 for the launch that a start's
// keeper receives: the token comes from GetSignIn and the harness folder is the agent's own.
func TestStartLaunchCarriesTheFetchedSignIn(t *testing.T) {
	t.Parallel()
	t.Run("a Claude Code start with a sign-in", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{}
		r, state := newSignInRunner(t, fetcher)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		launch, err := r.resolveLaunch(t.Context(), l, signInStartRequest(claudeHarness, proto.String(signInTestID)))
		if err != nil {
			t.Fatalf("the launch failed: %v", err)
		}
		if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
			t.Fatalf("GetSignIn was asked for %v, want the start's sign-in once", got)
		}
		if launch.SignIn == nil || launch.SignIn.ClaudeToken != signInTestToken ||
			launch.SignIn.Home != filepath.Join(state, "harness-homes", signInTestAgent) {
			t.Fatalf("the launch carries %+v, want the token and the agent's harness folder", launch.SignIn)
		}
		if _, err := r.resolveLaunch(t.Context(), l, signInStartRequest(claudeHarness, proto.String(signInTestID))); err != nil {
			t.Fatal(err)
		}
		if len(fetcher.requests()) != 1 {
			t.Error("a second launch of the same start fetched the sign-in again")
		}
	})

	t.Run("a Claude Code start without a sign-in keeps the owner's folder away", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{}
		r, state := newSignInRunner(t, fetcher)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		launch, err := r.resolveLaunch(t.Context(), l, signInStartRequest(claudeHarness, nil))
		if err != nil {
			t.Fatal(err)
		}
		if len(fetcher.requests()) != 0 {
			t.Error("a start without a sign-in called GetSignIn")
		}
		if launch.SignIn == nil || launch.SignIn.ClaudeToken != "" || launch.SignIn.Home != filepath.Join(state, "harness-homes", signInTestAgent) {
			t.Fatalf("the launch carries %+v, want the agent's own folder without a token", launch.SignIn)
		}
	})

	t.Run("a Codex start takes no Claude Code token since sprint B", func(t *testing.T) {
		t.Parallel()
		// Sprint B gives Codex its sessions (signin_codex_test.go), so a Claude Code token is not a
		// sign-in of a Codex start.
		fetcher := &signInFetcherDouble{}
		r, _ := newSignInRunner(t, fetcher)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		_, err := r.resolveLaunch(t.Context(), l, signInStartRequest(codexHarness, proto.String(signInTestID)))
		if startupReason(err) != linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT || len(fetcher.requests()) != 1 {
			t.Fatalf("a Codex start ended with %v after %d fetches, want signed out after one", err, len(fetcher.requests()))
		}
	})

	for name, reply := range map[string]func(string) (*linkv1.GetSignInResponse, error){
		"a refused fetch": func(string) (*linkv1.GetSignInResponse, error) {
			return nil, errors.New("permission denied")
		},
		"a token with a space": func(string) (*linkv1.GetSignInResponse, error) {
			return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: "two words"}}, nil
		},
		"a Codex session for a Claude Code start": func(string) (*linkv1.GetSignInResponse, error) {
			return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: []byte("{}")}}, nil
		},
	} {
		t.Run(name+" fails the start as signed out", func(t *testing.T) {
			t.Parallel()
			r, _ := newSignInRunner(t, &signInFetcherDouble{reply: reply})
			l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
			_, err := r.resolveLaunch(t.Context(), l, signInStartRequest(claudeHarness, proto.String(signInTestID)))
			if got := startupReason(err); got != linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT {
				t.Fatalf("the start failed with %v (%v), want signed out", got, err)
			}
		})
	}
}

// TestDirectStartRunsWithItsSignIn checks a whole start without a keeper: the guard receives the
// token and the agent's folder, and a start whose sign-in cannot be fetched fails as signed out
// before any process starts.
func TestDirectStartRunsWithItsSignIn(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	t.Run("the guard receives the sign-in", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var launched []adapterLaunch
		fetcher := &signInFetcherDouble{}
		f := newRunnerFixture(t, build, 2, func(o *Options) {
			inner := o.StartGuard
			o.SignIns = fetcher
			o.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
				mu.Lock()
				launched = append(launched, spec.Launch)
				mu.Unlock()
				return inner(ctx, spec)
			}
		})
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
		command.GetStartAgent().SignInId = proto.String(signInTestID)
		f.admit(t, command, nil).require(t, runnerDone)
		mu.Lock()
		defer mu.Unlock()
		if len(launched) != 1 || launched[0].SignIn == nil {
			t.Fatalf("the guard launched %d times without the sign-in", len(launched))
		}
		if got := launched[0].SignIn; got.ClaudeToken != signInTestToken || got.Home != filepath.Join(f.root, "harness-homes", runnerAgent) {
			t.Fatalf("the guard received %+v", got)
		}
	})

	t.Run("a sign-in that cannot be fetched", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
			return nil, errors.New("permission denied")
		}}
		f := newRunnerFixture(t, build, 2, func(o *Options) { o.SignIns = fetcher })
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
		command.GetStartAgent().SignInId = proto.String(signInTestID)
		f.admit(t, command, nil).require(t, runnerFail)
		f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT)
		if f.launches(runnerStart) != 0 {
			t.Error("a start whose sign-in could not be fetched launched its harness")
		}
	})
}

// TestDescriptionUsesAFreshHarnessFolder checks rules 27 and 36: a description fetches the sign-in
// that its command names, runs in a new harness folder of the state folder, and removes the folder
// when it ends.
func TestDescriptionUsesAFreshHarnessFolder(t *testing.T) {
	t.Parallel()
	describe := func(t *testing.T, fetcher *signInFetcherDouble, command *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, []adapterLaunch, string) {
		t.Helper()
		state := claimTestRoot(t)
		if err := os.Mkdir(filepath.Join(state, "runner"), 0o700); err != nil {
			t.Fatal(err)
		}
		var launched []adapterLaunch
		d := describer{
			stateDir: state, helper: "/opt/helper", filter: outputFixtureOptions(&outputEventRecorder{}).Filter, signIns: fetcher,
			resolve: func(context.Context, bool) (adapterLaunch, error) { return adapterLaunch{Program: "/opt/adapter"}, nil },
			start: func(_ context.Context, spec guardSpec) (*guardProcess, error) {
				launched = append(launched, spec.Launch)
				if spec.Launch.SignIn != nil {
					if info, err := os.Lstat(spec.Launch.SignIn.Home); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
						t.Errorf("the description's harness folder is not a private folder at the start: %v", err)
					}
				}
				return nil, errGuardStart
			},
		}
		report, err := d.Describe(t.Context(), "0190a0b0-0000-7000-8000-0000000000c1", command)
		if err != nil {
			t.Fatal(err)
		}
		return report, launched, state
	}

	t.Run("with a sign-in", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{}
		_, launched, state := describe(t, fetcher, &linkv1.DescribeHarness{Harness: claudeHarness, SignInId: proto.String(signInTestID)})
		if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
			t.Fatalf("GetSignIn was asked for %v", got)
		}
		if len(launched) != 1 || launched[0].SignIn == nil || launched[0].SignIn.ClaudeToken != signInTestToken {
			t.Fatalf("the description launched %+v", launched)
		}
		home := launched[0].SignIn.Home
		if filepath.Dir(home) != filepath.Join(state, "harness-homes") {
			t.Fatalf("the description's harness folder %q is not in the state folder's harness-homes", home)
		}
		if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
			t.Error("the description left its harness folder behind")
		}
	})

	t.Run("without a sign-in", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{}
		_, launched, _ := describe(t, fetcher, &linkv1.DescribeHarness{Harness: claudeHarness})
		if len(fetcher.requests()) != 0 {
			t.Error("a description without a sign-in called GetSignIn")
		}
		if len(launched) != 1 || launched[0].SignIn == nil || launched[0].SignIn.Home == "" || launched[0].SignIn.ClaudeToken != "" {
			t.Fatalf("the description launched %+v, want a fresh folder without a token", launched)
		}
	})

	t.Run("a sign-in that cannot be fetched", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
			return nil, errors.New("permission denied")
		}}
		report, launched, _ := describe(t, fetcher, &linkv1.DescribeHarness{Harness: claudeHarness, SignInId: proto.String(signInTestID)})
		if report.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT {
			t.Errorf("the description reported %v, want signed out", report.GetResult())
		}
		if len(launched) != 0 {
			t.Error("a description whose sign-in could not be fetched launched its harness")
		}
	})
}

func TestClaudeDescriptionRestoresPortableCredentials(t *testing.T) {
	t.Parallel()
	d := describer{stateDir: claimTestRoot(t)}
	for _, name := range []string{"", claudeHarness} {
		credentials := []byte(`{"claudeAiOauth":{"accessToken":"fixture","refreshToken":"test"}}`)
		launch := adapterLaunch{Harness: name, SignIn: &harnessSignIn{ClaudeCredentials: credentials}}
		prepared, cleanup, err := d.withDescriptionHome(t.Context(), launch)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup(false)
		folder, ok := signInEnvValue(claudeEnvironment(prepared), "CLAUDE_CONFIG_DIR")
		if !ok {
			t.Fatal("missing Claude config folder")
		}
		document, err := os.ReadFile(filepath.Join(folder, ".credentials.json"))
		if err != nil || string(document) != string(credentials) {
			t.Fatalf("Claude profile %q did not receive its selected account in its temporary home: %v", name, err)
		}
	}
}

// TestUsageObservationNamesTheSignIn checks rule 47: a live reading of a start that used a sign-in
// names that sign-in.
func TestUsageObservationNamesTheSignIn(t *testing.T) {
	t.Parallel()
	events := make(chan *linkv1.Event, 1)
	state := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: state, Limit: 1, RunID: runnerRun, Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
			events <- event
			return 1, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stop)
	account := strings.Repeat("ab", 32)
	sink := r.signInLimitSink(claudeHarness, account, signInTestID, 7)
	if sink == nil {
		t.Fatal("a start with an account got no receiver of its readings")
	}
	sink(&linkv1.AccountLimitReading{Key: "five_hour", Signal: linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED})
	select {
	case event := <-events:
		if got := event.GetAccountUsageObserved().GetSignInId(); got != signInTestID {
			t.Fatalf("the reading names the sign-in %q, want %q", got, signInTestID)
		}
		if event.GetAccountUsageObserved().CredentialRevision != 7 {
			t.Fatal("the usage reading lost the launch credential revision")
		}
	case <-t.Context().Done():
		t.Fatal("no reading was reported")
	}
}
