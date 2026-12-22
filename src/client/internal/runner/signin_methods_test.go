package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestGuardDiscardsDeclaredSignInMethodVariables(t *testing.T) {
	t.Parallel()
	source := AgentEnvironment([]string{
		"ANTHROPIC_API_KEY=service", "CLAUDE_CODE_USE_VERTEX=1", "AWS_ACCESS_KEY_ID=service",
		"GOOGLE_APPLICATION_CREDENTIALS=service", "CLOUD_ML_REGION=service", "OPENAI_API_KEY=service",
		"CODEX_API_KEY=service", `DEFAULT_AUTH_REQUEST={"methodId":"api-key"}`, "EDITOR=vi",
	})
	env, ok := guardEnvironment(source, adapterLaunch{Harness: claudeHarness})
	if !ok {
		t.Fatal("The guard refused the service environment.")
	}
	if !slices.Contains(env, "EDITOR=vi") {
		t.Error("The guard dropped an unrelated declared variable.")
	}
	for _, value := range source[:len(source)-2] {
		if slices.Contains(env, value) {
			t.Errorf("The guard passed the declared sign-in variable %q.", value)
		}
	}
}

func TestStartLaunchWithAnAPIKey(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{claudeHarness, codexHarness} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
				return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ApiKey{ApiKey: "test-start-key"}}, nil
			}}
			r, state := newSignInRunner(t, fetcher)
			if harness == codexHarness {
				home, err := agentHarnessHome(state, signInTestAgent)
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{codexAuthName, codexLockName} {
					if err := os.Symlink(filepath.Join(state, name), filepath.Join(home, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			lead := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
			launch, err := r.resolveLaunch(t.Context(), lead, signInStartRequest(harness, proto.String(signInTestID)))
			if err != nil || launch.SignIn == nil {
				t.Fatalf("The key failed to reach the start launch: %v", err)
			}
			env, ok := methodEnvironment(launch)
			if !ok || len(env) == 0 || env[0] != map[string]string{
				claudeHarness: "ANTHROPIC_API_KEY=test-start-key",
				codexHarness:  "OPENAI_API_KEY=test-start-key",
			}[harness] {
				t.Fatal("The start launch did not supply the fetched key to the guard.")
			}
			if harness == codexHarness {
				config, err := os.ReadFile(filepath.Join(launch.SignIn.Home, "config.toml"))
				if err != nil || string(config) != "cli_auth_credentials_store = \"ephemeral\"\n" {
					t.Fatalf("The Codex home did not select in-memory storage: %v", err)
				}
				for _, name := range []string{codexAuthName, codexLockName} {
					if _, err := os.Lstat(filepath.Join(launch.SignIn.Home, name)); !os.IsNotExist(err) {
						t.Fatalf("The Codex key start still has the previous session's %s: %v", name, err)
					}
				}
			}
			if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
				t.Errorf("The start fetched %v. Want one fetch of the named sign-in.", got)
			}
		})
	}
}

func TestDescribeWithAnAPIKeyUsesTheGuard(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		harness string
		key     string
		config  string
		env     []string
		failure linkv1.HarnessDescriptionFailure
	}{
		{claudeHarness, "test-claude-key", "", []string{"ANTHROPIC_API_KEY=test-claude-key"}, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING},
		{codexHarness, "test-codex-key", "cli_auth_credentials_store = \"ephemeral\"\n",
			[]string{"OPENAI_API_KEY=test-codex-key", `DEFAULT_AUTH_REQUEST={"methodId":"api-key"}`},
			linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING},
		{claudeHarness, "invalid key", "", nil, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
		{codexHarness, "", "", nil, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
	} {
		t.Run(tc.harness+"/"+tc.key, func(t *testing.T) {
			t.Parallel()
			fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
				return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ApiKey{ApiKey: tc.key}}, nil
			}}
			var home string
			d := describer{
				harness: tc.harness, stateDir: claimTestRoot(t), signIns: fetcher,
				filter: fixtureFilter(),
				resolve: func(context.Context, bool) (adapterLaunch, error) {
					return adapterLaunch{Harness: tc.harness}, nil
				},
				start: func(_ context.Context, spec guardSpec) (*guardProcess, error) {
					home = spec.Launch.SignIn.Home
					env, ok := methodEnvironment(spec.Launch)
					if !ok || !slices.Equal(env, tc.env) {
						t.Errorf("The guard key environment was %q. Want %q.", env, tc.env)
					}
					if tc.config != "" {
						data, err := os.ReadFile(filepath.Join(home, "config.toml"))
						if err != nil || string(data) != tc.config {
							t.Errorf("The Codex key check requires in-memory storage. The configuration was %q, with error %v.", data, err)
						}
						if _, err := os.Lstat(filepath.Join(home, "auth.json")); !os.IsNotExist(err) {
							t.Errorf("The Codex key check created an auth.json entry: %v.", err)
						}
					}
					return nil, errGuardAdapter
				},
			}
			report, err := d.Describe(t.Context(), "describe", &linkv1.DescribeHarness{
				Harness: tc.harness, SignInId: proto.String(signInTestID),
			})
			if err != nil || report.GetFailure() != tc.failure {
				t.Fatalf("The key check ended with %v and %v. Want %v.", report.GetFailure(), err, tc.failure)
			}
			if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
				t.Errorf("The key check fetched %v. Want one fetch of the named sign-in.", got)
			}
			if home != "" {
				if _, err := os.Lstat(home); !os.IsNotExist(err) {
					t.Errorf("The key check left its temporary harness home: %v.", err)
				}
			}
		})
	}
}

func TestCodexKeyKeepsEphemeralStorageWithAgentFiles(t *testing.T) {
	t.Parallel()
	const settings = "model = \"fixture-model\"\n[mcp_servers.docs]\ncommand = \"/opt/docs\"\n"
	files := []*linkv1.AgentFile{{Path: "config.toml", Content: []byte(codexHomeConfig + settings)}}
	fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
		return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ApiKey{ApiKey: "test-codex-key"}}, nil
	}}
	r, state := newSignInRunner(t, fetcher)
	r.opts.StartFiles = &startFilesDouble{pages: onePage(files...)}
	request := filesStart(codexHarness, files)
	request.SignInId = proto.String(signInTestID)
	lead := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
	if reason := r.prepareSignIn(t.Context(), lead, request); reason != startPrepared {
		t.Fatalf("The Codex start with agent files failed: %v", reason)
	}
	path := filepath.Join(state, harnessHomesName, signInTestAgent, codexConfigName)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "cli_auth_credentials_store = \"ephemeral\"\n"+settings {
		t.Fatalf("The Codex configuration lost ephemeral storage or its agent settings: %q, %v", data, err)
	}
}

func TestPlatformLaunchAndCredentialDeletion(t *testing.T) {
	t.Parallel()
	const document = `{"type":"service_account","private_key":"fixture-private\nkey"}`
	platform := &linkv1.PlatformSecret{
		Platform: "vertex", CredentialsFile: []byte(document),
		Variables: []*linkv1.SecretVariable{{Name: "ANTHROPIC_VERTEX_PROJECT_ID", Value: "test-project"}},
	}
	revision := uint64(1)
	fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
		return &linkv1.GetSignInResponse{Revision: revision, Material: &linkv1.GetSignInResponse_Platform{Platform: platform}}, nil
	}}
	r, state := newSignInRunner(t, fetcher)
	lead := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
	launch, err := r.resolveLaunch(t.Context(), lead, signInStartRequest(claudeHarness, proto.String(signInTestID)))
	if err != nil {
		t.Fatal(err)
	}
	path := launch.SignIn.CloudFile
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("The cloud launch needs a private credential file: %v", err)
	}
	env, ok := methodEnvironment(launch)
	if !ok || !slices.Equal(env, []string{"CLAUDE_CODE_USE_VERTEX=1",
		"ANTHROPIC_VERTEX_PROJECT_ID=test-project", "GOOGLE_APPLICATION_CREDENTIALS=" + path}) {
		t.Fatal("The cloud launch did not select Vertex with the private credential file.")
	}
	revision = 2
	newer, err := fetchHarnessSignIn(t.Context(), fetcher, state, claudeHarness, signInTestID)
	if err != nil {
		t.Fatal(err)
	}
	request := &linkv1.DeleteSignInCredentials{Harness: claudeHarness, SignInId: signInTestID, ThroughRevision: 1}
	for range 2 {
		if got := r.DeleteSignInCredentials(request); got != actionDone {
			t.Fatalf("Credential deletion returned %v.", got)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("The revoked revision still exists: %v", err)
	}
	if data, err := os.ReadFile(newer.CloudFile); err != nil || string(data) != document {
		t.Fatalf("The deletion changed the newer credential file: %v", err)
	}
	revision = 1
	if _, err := fetchHarnessSignIn(t.Context(), fetcher, state, claudeHarness, signInTestID); err != acpSignedOut {
		t.Fatalf("A stale fetch returned %v. Want signed out.", err)
	}
	secrets, ok := PlatformSecrets(platform)
	if !ok || !slices.Contains(secrets, "fixture-private\nkey") || !slices.Contains(secrets, `fixture-private\nkey`) {
		t.Fatal("The filter must learn both spellings of the private key.")
	}
}
