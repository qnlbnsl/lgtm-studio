package runner

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The sign-ins of Codex, stage 2, part 6, sprint B. No test runs the real Codex: the device sign-in
// runs a scripted stand-in for the pinned app-server under the real guard.

const (
	codexTestAgent2 = "0190a0b0-0000-7000-8000-0000000000a2"
	codexTestStart2 = "0190a0b0-0000-7000-8000-0000000000b2"
)

// codexTestSession returns a session document whose tokens carry mark.
func codexTestSession(mark string) []byte {
	return []byte(`{"auth_mode":"chatgpt","tokens":{"id_token":"id-` + mark + `","access_token":"access-` + mark +
		`","refresh_token":"refresh-` + mark + `","account_id":"account"},"last_refresh":"2026-12-02T00:00:00Z"}`)
}

// codexSessionReply answers GetSignIn with a session of the revision.
func codexSessionReply(document []byte, revision uint64) func(string) (*linkv1.GetSignInResponse, error) {
	return func(string) (*linkv1.GetSignInResponse, error) {
		return &linkv1.GetSignInResponse{Revision: revision, Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: document}}, nil
	}
}

// requireMode fails when path does not have the permission bits.
func requireCodexFileMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != mode || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("%s: %v, %v, want a file of mode %v", path, info, err, mode)
	}
}

// TestCodexStartLinksTheMachineSession checks rules 18, 20, 25, 26 and 29: a Codex start runs in the
// agent's own harness folder with exactly one setting, its auth.json and auth.lock lead to the
// machine's session of its sign-in, two agents share one session, a renewal that waits to be sent is
// never overwritten by an older document, and a start without a usable session fails as signed
// out.
func TestCodexStartLinksTheMachineSession(t *testing.T) {
	t.Parallel()
	first := codexTestSession("first")
	fetcher := &signInFetcherDouble{reply: codexSessionReply(first, 3)}
	r, state := newSignInRunner(t, fetcher)
	l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
	launch, err := r.resolveLaunch(t.Context(), l, signInStartRequest(codexHarness, proto.String(signInTestID)))
	if err != nil {
		t.Fatalf("the launch failed: %v", err)
	}
	session := filepath.Join(state, "sign-ins", "codex", signInTestID)
	home := filepath.Join(state, "harness-homes", signInTestAgent)
	if launch.SignIn == nil || launch.SignIn.Home != home || launch.SignIn.CodexSession != session || launch.SignIn.ClaudeToken != "" {
		t.Fatalf("the launch carries %+v, want the agent's folder and the session folder", launch.SignIn)
	}
	if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
		t.Fatalf("GetSignIn was asked for %v", got)
	}
	env, ok := guardEnvironment([]string{"PATH=/usr/bin", "CODEX_HOME=/home/owner/.codex"}, launch)
	if value, _ := signInEnvValue(env, "CODEX_HOME"); !ok || value != home {
		t.Fatalf("the guard passed CODEX_HOME=%q, want the agent's folder", value)
	}

	// The session folder (rule 18).
	for _, folder := range []string{filepath.Join(state, "sign-ins"), filepath.Join(state, "sign-ins", "codex"), session} {
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s is not a private folder: %v", folder, err)
		}
	}
	requireCodexFileMode(t, filepath.Join(session, "auth.json"), 0o600)
	if data, _ := os.ReadFile(filepath.Join(session, "auth.json")); string(data) != string(first) {
		t.Fatalf("the session file holds %q", data)
	}
	if record, ok := readCodexSessionRecord(session); !ok || record.revision != 3 || record.digest != sha256.Sum256(first) {
		t.Fatalf("the file revision holds %+v", record)
	}

	// The harness folder (rule 25).
	if data, err := os.ReadFile(filepath.Join(home, "config.toml")); err != nil || string(data) != "cli_auth_credentials_store = \"file\"\n" {
		t.Fatalf("config.toml holds %q, %v", data, err)
	}
	entries, _ := os.ReadDir(home)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"auth.json", "auth.lock", "config.toml"}) {
		t.Fatalf("the harness folder holds %v", names)
	}
	for _, name := range []string{"auth.json", "auth.lock"} {
		if target, err := os.Readlink(filepath.Join(home, name)); err != nil || target != filepath.Join(session, name) {
			t.Fatalf("%s leads to %q, %v", name, target, err)
		}
	}

	// A second agent of the same sign-in shares the session (rule 26), and its start does not
	// replace a renewal that waits to be sent (rule 20).
	renewed := codexTestSession("renewed")
	if err := os.WriteFile(filepath.Join(home, "auth.json"), renewed, 0o600); err != nil {
		t.Fatal(err)
	}
	second := &lead{agent: codexTestAgent2, id: codexTestStart2, run: runnerRun}
	request := signInStartRequest(codexHarness, proto.String(signInTestID))
	request.AgentId = codexTestAgent2
	launch2, err := r.resolveLaunch(t.Context(), second, request)
	if err != nil || launch2.SignIn.CodexSession != session {
		t.Fatalf("the second start got %+v, %v", launch2.SignIn, err)
	}
	if data, _ := os.ReadFile(filepath.Join(state, "harness-homes", codexTestAgent2, "auth.json")); string(data) != string(renewed) {
		t.Fatalf("the second agent reads %q, want the renewed session", data)
	}

	// A newer revision of the server replaces the file.
	newer := codexTestSession("newer")
	fetcher.mu.Lock()
	fetcher.reply = codexSessionReply(newer, 4)
	fetcher.mu.Unlock()
	third := &lead{agent: codexTestAgent2, id: "0190a0b0-0000-7000-8000-0000000000b3", run: runnerRun}
	if _, err := r.resolveLaunch(t.Context(), third, request); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(home, "auth.json")); string(data) != string(newer) {
		t.Fatalf("the session holds %q after the server's revision 4", data)
	}

	t.Run("a start without a sign-in gets no session", func(t *testing.T) {
		t.Parallel()
		fetcher := &signInFetcherDouble{}
		r, state := newSignInRunner(t, fetcher)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		launch, err := r.resolveLaunch(t.Context(), l, signInStartRequest(codexHarness, nil))
		if err != nil || len(fetcher.requests()) != 0 || launch.SignIn == nil || launch.SignIn.CodexSession != "" {
			t.Fatalf("the start got %+v, %v after %d fetches", launch.SignIn, err, len(fetcher.requests()))
		}
		home := filepath.Join(state, "harness-homes", signInTestAgent)
		if _, err := os.Lstat(filepath.Join(home, "auth.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a start without a sign-in has an auth.json")
		}
		if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
			t.Fatal("a start without a sign-in has no config.toml")
		}
	})

	for name, reply := range map[string]func(string) (*linkv1.GetSignInResponse, error){
		"a refused fetch": func(string) (*linkv1.GetSignInResponse, error) { return nil, errors.New("permission denied") },
		"a Claude Code token for a Codex start": func(string) (*linkv1.GetSignInResponse, error) {
			return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: signInTestToken}}, nil
		},
		"a session without tokens": codexSessionReply([]byte(`{"tokens":{"access_token":"a"}}`), 1),
	} {
		t.Run(name+" fails the start as signed out", func(t *testing.T) {
			t.Parallel()
			r, state := newSignInRunner(t, &signInFetcherDouble{reply: reply})
			l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
			_, err := r.resolveLaunch(t.Context(), l, signInStartRequest(codexHarness, proto.String(signInTestID)))
			if got := startupReason(err); got != linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT {
				t.Fatalf("the start failed with %v (%v), want signed out", got, err)
			}
			if _, err := os.Lstat(filepath.Join(state, "sign-ins", "codex", signInTestID, "auth.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a refused sign-in left a session file")
			}
		})
	}
}

// TestCodexRenewalReachesTheServer checks rules 19, 20 and 33: a session that Codex rewrote is
// masked first and sent with PutSignIn and the revision it started from; the stored revision is
// kept; an unchanged file is not sent again; and when the server has a newer revision, the client
// fetches it and replaces its file.
func TestCodexRenewalReachesTheServer(t *testing.T) {
	t.Parallel()
	fetcher := &signInFetcherDouble{reply: codexSessionReply(codexTestSession("first"), 5)}
	store := &signInStoreDouble{stored: true}
	refusing := &refusingStore{signInStoreDouble: store}
	state := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: state, Limit: 1, RunID: runnerRun, SignIns: fetcher, SignInStore: refusing,
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stop)
	session, err := syncCodexSession(t.Context(), fetcher, state, signInTestID)
	if err != nil {
		t.Fatal(err)
	}
	r.sendRenewedCodexSessions(t.Context())
	if _, puts, _ := store.state(); len(puts) != 0 {
		t.Fatalf("an unchanged session was sent: %v", puts)
	}

	// Codex writes a new file beside the old one and renames it over the link's target.
	renewed := codexTestSession("renewed")
	temporary := filepath.Join(session, ".auth.json.tmp")
	if err := os.WriteFile(temporary, renewed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporary, filepath.Join(session, "auth.json")); err != nil {
		t.Fatal(err)
	}
	r.sendRenewedCodexSessions(t.Context())
	masked, puts, maskedFirst := store.state()
	want := &linkv1.PutSignInRequest{SignInId: signInTestID, BaseRevision: 5,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: renewed}}
	if len(puts) != 1 || !proto.Equal(puts[0], want) || !maskedFirst[0] {
		t.Fatalf("PutSignIn received %v, masked first %v", puts, maskedFirst)
	}
	for _, secret := range []string{"access-renewed", "refresh-renewed", "id-renewed"} {
		if !slices.Contains(masked, secret) {
			t.Errorf("the filter did not learn %q: %v", secret, masked)
		}
	}
	storedRevision := want.BaseRevision + 1
	if record, _ := readCodexSessionRecord(session); record.revision != storedRevision || record.digest != sha256.Sum256(renewed) {
		t.Fatalf("the file revision holds %+v after the store", record)
	}
	r.sendRenewedCodexSessions(t.Context())
	if _, puts, _ := store.state(); len(puts) != 1 {
		t.Fatalf("a sent session was sent again: %d calls", len(puts))
	}

	// A refusal at the stored revision leaves the local session in place without a fetch.
	store.mu.Lock()
	refusing.revision = storedRevision
	store.mu.Unlock()
	if err := os.WriteFile(filepath.Join(session, "auth.json"), codexTestSession("late"), 0o600); err != nil {
		t.Fatal(err)
	}
	newest := codexTestSession("newest")
	fetcher.mu.Lock()
	fetcher.reply = codexSessionReply(newest, 9)
	fetcher.mu.Unlock()
	r.sendRenewedCodexSessions(t.Context())
	if _, puts, _ := store.state(); len(puts) != 2 || puts[1].GetBaseRevision() != storedRevision {
		t.Fatalf("expected a second PutSignIn based on revision %d, got %v", storedRevision, puts)
	}
	if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID}) {
		t.Fatalf("expected only the initial fetch after the refusal, got %v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(session, "auth.json")); string(data) != string(codexTestSession("late")) {
		t.Fatalf("a refusal without a newer revision replaced the file with %q", data)
	}

	// A refusal at a newer revision makes the client fetch the server's document.
	store.mu.Lock()
	refusing.revision = 9
	store.mu.Unlock()
	r.sendRenewedCodexSessions(t.Context())
	if got := fetcher.requests(); !slices.Equal(got, []string{signInTestID, signInTestID}) {
		t.Fatalf("expected one more fetch for the newer revision, got %v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(session, "auth.json")); string(data) != string(newest) {
		t.Fatalf("the session holds %q, want the server's newer document", data)
	}
	if record, _ := readCodexSessionRecord(session); record.revision != 9 {
		t.Fatalf("the file revision holds %+v, want 9", record)
	}
}

// refusingStore refuses PutSignIn with the configured server revision when it is nonzero.
// The double's lock protects revision.
type refusingStore struct {
	*signInStoreDouble
	revision uint64
}

func (s *refusingStore) PutSignIn(ctx context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	response, err := s.signInStoreDouble.PutSignIn(ctx, request)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revision != 0 {
		return &linkv1.PutSignInResponse{Revision: s.revision, Stored: false}, nil
	}
	return response, err
}

// codexAppServerStandIn writes an executable stand-in for the pinned Codex app-server. It answers
// initialize and account/login/start with address and the code ABCD-1234, writes what it saw into
// the home folder, and then runs completion: shell lines that run after the code was shown.
func codexAppServerStandIn(t *testing.T, address, completion string) (string, [32]byte) {
	t.Helper()
	script := `#!/bin/sh
[ "$1" = app-server ] || exit 3
printf '%s' "$CODEX_HOME" > "$HOME/codex-home"
cat "$CODEX_HOME/config.toml" > "$HOME/codex-config"
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*) printf '%s\n' '{"id":1,"result":{"userAgent":"stand-in"}}' ;;
    *'"method":"account/login/start"'*)
      printf '%s\n' '{"method":"account/updated","params":{}}'
      printf '%s\n' '{"id":2,"result":{"type":"chatgptDeviceCode","loginId":"login-1","verificationUrl":"` + address + `","userCode":"ABCD-1234"}}'
` + completion + `
      ;;
    *'"method":"account/login/cancel"'*)
      printf '%s' "$line" > "$HOME/cancelled"
      printf '%s\n' '{"id":3,"result":{"status":"canceled"}}' ;;
  esac
done
`
	path := filepath.Join(claimTestRoot(t), "codex")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, sha256.Sum256([]byte(script))
}

func newCodexAttemptRunner(t *testing.T, helper, program string, digest [32]byte, store *signInStoreDouble) (*Runner, chan *linkv1.Event, string) {
	t.Helper()
	state := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: state, Limit: 1, RunID: runnerRun, HelperExecutable: helper,
		Env:  []string{"HOME=" + state, "PATH=/usr/bin:/bin"},
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
			return adapterLaunch{Harness: codexHarness, CodexOverride: program, Members: map[string][32]byte{program: digest}}, nil
		},
		Filter: OutputFilter{
			NewText: func() TextStream { return &signInMaskStream{store: store} },
			Display: func(text string, _ int) string { return text },
			SafeKey: func(string) bool { return true },
		},
		SignInStore: store,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = r.Shutdown(ctx)
	})
	return r, make(chan *linkv1.Event, 8), state
}

func codexBegin(method linkv1.SignInMethod) *linkv1.BeginSignIn {
	return &linkv1.BeginSignIn{AttemptId: signInAttemptID, SignInId: signInTestID, Harness: codexHarness, Method: method}
}

// waitForCodexEnd returns the code that the attempt reported, if any, and its outcome.
func waitForCodexEnd(t *testing.T, events chan *linkv1.Event) (*linkv1.SignInCode, linkv1.SignInOutcome) {
	t.Helper()
	var code *linkv1.SignInCode
	timeout := time.After(20 * time.Second)
	for {
		select {
		case event := <-events:
			if got := event.GetSignInCode(); got != nil {
				code = got
			}
			if finished := event.GetSignInFinished(); finished != nil {
				if finished.GetAttemptId() != signInAttemptID {
					t.Fatalf("the attempt %q finished", finished.GetAttemptId())
				}
				return code, finished.GetOutcome()
			}
		case <-timeout:
			t.Fatal("the attempt did not finish")
		}
	}
}

// TestCodexDeviceSignIn checks rules 27 and 50 to 58 with a scripted app-server under the real
// guard: the attempt runs in a new harness folder with the one setting, reports the address and
// the code, stores the session that the app-server wrote with the attempt after the filter learned
// it, keeps it as this machine's session, and leaves no folder behind. A cancellation sends
// account/login/cancel, and an address on another host is never reported.
func TestCodexDeviceSignIn(t *testing.T) {
	t.Parallel()
	helper := buildACPFixture(t).helper
	session := string(codexTestSession("device"))

	t.Run("the owner approves the code", func(t *testing.T) {
		t.Parallel()
		program, digest := codexAppServerStandIn(t, "https://auth.openai.com/codex/device",
			`      printf '%s' '`+session+`' > "$CODEX_HOME/auth.json"
      printf '%s\n' '{"method":"account/login/completed","params":{"loginId":"login-1","success":true,"error":null}}'`)
		store := &signInStoreDouble{stored: true}
		r, events, state := newCodexAttemptRunner(t, helper, program, digest, store)
		emit := func(_ context.Context, event *linkv1.Event) (uint64, error) { events <- event; return 1, nil }
		if got := r.BeginSignIn(codexBegin(linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE), emit); got != actionDone {
			t.Fatalf("BeginSignIn answered %v", got)
		}
		code, outcome := waitForCodexEnd(t, events)
		if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
			t.Fatalf("the attempt ended %v", outcome)
		}
		if code == nil || code.GetVerificationUrl() != "https://auth.openai.com/codex/device" || code.GetUserCode() != "ABCD-1234" ||
			code.GetAttemptId() != signInAttemptID || time.Until(code.GetExpiresAt().AsTime()) < 14*time.Minute {
			t.Fatalf("the attempt reported the code %v", code)
		}
		home, _ := os.ReadFile(filepath.Join(state, "codex-home"))
		if filepath.Dir(string(home)) != filepath.Join(state, "harness-homes") || !strings.HasPrefix(filepath.Base(string(home)), "describe-") {
			t.Fatalf("the app-server ran with CODEX_HOME=%q", home)
		}
		if config, _ := os.ReadFile(filepath.Join(state, "codex-config")); string(config) != "cli_auth_credentials_store = \"file\"\n" {
			t.Fatalf("the app-server's config.toml held %q", config)
		}
		masked, puts, maskedFirst := store.state()
		attempt := signInAttemptID
		want := &linkv1.PutSignInRequest{SignInId: signInTestID, AttemptId: &attempt,
			Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(session)}}
		if len(puts) != 1 || !proto.Equal(puts[0], want) || !maskedFirst[0] || !slices.Contains(masked, "refresh-device") {
			t.Fatalf("PutSignIn received %v, masked first %v, masked %v", puts, maskedFirst, masked)
		}
		kept := filepath.Join(state, "sign-ins", "codex", signInTestID)
		if data, _ := os.ReadFile(filepath.Join(kept, "auth.json")); string(data) != session {
			t.Fatalf("the machine keeps the session %q", data)
		}
		if record, ok := readCodexSessionRecord(kept); !ok || record.revision != 1 {
			t.Fatalf("the kept session has the record %+v", record)
		}
		requireNoAttemptFolders(t, state)
	})

	t.Run("the owner cancels", func(t *testing.T) {
		t.Parallel()
		program, digest := codexAppServerStandIn(t, "https://auth.openai.com/codex/device", "")
		store := &signInStoreDouble{stored: true}
		r, events, state := newCodexAttemptRunner(t, helper, program, digest, store)
		emit := func(_ context.Context, event *linkv1.Event) (uint64, error) { events <- event; return 1, nil }
		if got := r.BeginSignIn(codexBegin(linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE), emit); got != actionDone {
			t.Fatalf("BeginSignIn answered %v", got)
		}
		// The code arrives first; the cancellation follows it.
		select {
		case event := <-events:
			if event.GetSignInCode() == nil {
				t.Fatalf("the first report was %v", event)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("no code was reported")
		}
		if got := r.CancelSignIn(&linkv1.CancelSignIn{AttemptId: signInAttemptID}); got != actionDone {
			t.Fatalf("CancelSignIn answered %v", got)
		}
		if _, outcome := waitForCodexEnd(t, events); outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_CANCELLED {
			t.Fatalf("the attempt ended %v", outcome)
		}
		if line, _ := os.ReadFile(filepath.Join(state, "cancelled")); !strings.Contains(string(line), `"loginId":"login-1"`) {
			t.Fatalf("the app-server received the cancellation %q", line)
		}
		if _, puts, _ := store.state(); len(puts) != 0 {
			t.Fatalf("a cancelled attempt stored %v", puts)
		}
		requireNoAttemptFolders(t, state)
	})

	t.Run("an address on another host", func(t *testing.T) {
		t.Parallel()
		program, digest := codexAppServerStandIn(t, "https://auth.example.com/codex/device", "")
		store := &signInStoreDouble{stored: true}
		r, events, _ := newCodexAttemptRunner(t, helper, program, digest, store)
		emit := func(_ context.Context, event *linkv1.Event) (uint64, error) { events <- event; return 1, nil }
		if got := r.BeginSignIn(codexBegin(linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE), emit); got != actionDone {
			t.Fatalf("BeginSignIn answered %v", got)
		}
		code, outcome := waitForCodexEnd(t, events)
		if code != nil || outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER {
			t.Fatalf("the attempt reported %v and ended %v", code, outcome)
		}
	})

	t.Run("a machine without Codex", func(t *testing.T) {
		t.Parallel()
		store := &signInStoreDouble{stored: true}
		r, events, _ := newCodexAttemptRunner(t, helper, "/nonexistent/codex", [32]byte{}, store)
		r.opts.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
			return adapterLaunch{}, errGuardAdapter
		}
		emit := func(_ context.Context, event *linkv1.Event) (uint64, error) { events <- event; return 1, nil }
		if got := r.BeginSignIn(codexBegin(linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE), emit); got != actionDone {
			t.Fatalf("BeginSignIn answered %v", got)
		}
		if _, outcome := waitForCodexEnd(t, events); outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING {
			t.Fatalf("the attempt ended %v", outcome)
		}
	})
}

// TestCodexExistingFolderSignIn checks rule 66 for Codex: the owner's .codex and a named login
// folder are read once, masked first, stored with the attempt and kept as this machine's session.
func TestCodexExistingFolderSignIn(t *testing.T) {
	t.Parallel()
	for _, named := range []bool{false, true} {
		t.Run(fmt.Sprintf("named folder %v", named), func(t *testing.T) {
			t.Parallel()
			store := &signInStoreDouble{stored: true}
			r, events, state := newCodexAttemptRunner(t, "/opt/helper", "/opt/codex", [32]byte{}, store)
			folder := filepath.Join(state, ".codex")
			request := codexBegin(linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER)
			if named {
				folder = filepath.Join(state, "login")
				request.LoginFolder = proto.String(folder)
			}
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			document := codexTestSession("owner")
			if err := os.WriteFile(filepath.Join(folder, "auth.json"), document, 0o600); err != nil {
				t.Fatal(err)
			}
			emit := func(_ context.Context, event *linkv1.Event) (uint64, error) { events <- event; return 1, nil }
			if got := r.BeginSignIn(request, emit); got != actionDone {
				t.Fatalf("BeginSignIn answered %v", got)
			}
			if _, outcome := waitForCodexEnd(t, events); outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
				t.Fatalf("the attempt ended %v", outcome)
			}
			_, puts, maskedFirst := store.state()
			if len(puts) != 1 || string(puts[0].GetSessionDocument()) != string(document) || puts[0].GetAttemptId() != signInAttemptID || !maskedFirst[0] {
				t.Fatalf("PutSignIn received %v, masked first %v", puts, maskedFirst)
			}
			kept, _ := os.ReadFile(filepath.Join(state, "sign-ins", "codex", signInTestID, "auth.json"))
			if string(kept) != string(document) {
				t.Fatalf("the machine keeps %q", kept)
			}
		})
	}
}
