package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The sign-in attempts of stage 2, part 6, rules 63 to 68 and 74, with a scripted stand-in for
// `claude setup-token` under the real guard. No test runs the real Claude Code.

const (
	signInAttemptID = "6a1d4b63-9f2c-4e8b-8d3f-1c2e3f4a5b6c"
	// signInScriptToken is the token that the stand-in prints, in two writes.
	signInScriptToken = "sk-ant-oat01-Zm9yLXRoZS1zaWduLWluLXRlcm1pbmFsLW9ubHktbm90LWEtcmVhbC10b2tlbg_AA"
)

// signInStoreDouble stands for the link's PutSignIn and the filter's registration of a secret.
type signInStoreDouble struct {
	mu     sync.Mutex
	masked []string
	puts   []*linkv1.PutSignInRequest
	// maskedFirst says, for each put, whether its secret was masked before the call.
	maskedFirst []bool
	stored      bool
}

func (s *signInStoreDouble) MaskSignIn(values ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.masked = append(s.masked, values...)
}

func (s *signInStoreDouble) PutSignIn(_ context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts = append(s.puts, proto.CloneOf(request))
	secret := request.GetClaudeToken()
	if secret == "" {
		secret = string(request.GetSessionDocument())
	}
	s.maskedFirst = append(s.maskedFirst, slices.ContainsFunc(s.masked, func(value string) bool {
		return value != "" && strings.Contains(secret, value)
	}))
	return &linkv1.PutSignInResponse{Revision: 1, Stored: s.stored}, nil
}

func (s *signInStoreDouble) state() ([]string, []*linkv1.PutSignInRequest, []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.masked), slices.Clone(s.puts), slices.Clone(s.maskedFirst)
}

// signInMaskStream masks every value that the store double registered, as the link's filter does.
type signInMaskStream struct{ store *signInStoreDouble }

func (m *signInMaskStream) Push(piece []byte) string {
	masked, _, _ := m.store.state()
	text := string(piece)
	for _, value := range masked {
		text = strings.ReplaceAll(text, value, "[redacted]")
	}
	return text
}

func (m *signInMaskStream) Flush() string { return "" }

// signInReports records the reports of the attempts.
type signInReports struct {
	mu       sync.Mutex
	output   []*linkv1.SignInOutput
	finished chan *linkv1.SignInFinished
}

func (r *signInReports) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if output := event.GetSignInOutput(); output != nil {
		r.output = append(r.output, proto.CloneOf(output))
	}
	if finished := event.GetSignInFinished(); finished != nil {
		r.finished <- proto.CloneOf(finished)
	}
	return 1, nil
}

// text returns the relayed output, and fails when the pieces do not follow each other.
func (r *signInReports) text(t *testing.T) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var text []byte
	for _, piece := range r.output {
		if piece.GetAttemptId() != signInAttemptID || piece.GetOffset() != uint64(len(text)) {
			t.Fatalf("a piece of output names %q at %d after %d bytes", piece.GetAttemptId(), piece.GetOffset(), len(text))
		}
		text = append(text, piece.GetData()...)
	}
	return string(text)
}

func (r *signInReports) wait(t *testing.T) linkv1.SignInOutcome {
	t.Helper()
	select {
	case finished := <-r.finished:
		if finished.GetAttemptId() != signInAttemptID {
			t.Fatalf("the attempt %q finished", finished.GetAttemptId())
		}
		return finished.GetOutcome()
	case <-time.After(20 * time.Second):
		t.Fatal("the attempt did not finish")
		return 0
	}
}

// buildSignInHelper builds the client, whose agent-guard role the guard runs.
func buildSignInHelper(t *testing.T) string {
	t.Helper()
	helper := filepath.Join(claimTestRoot(t), "client-guard")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", helper, "../../cmd/lgtm-client")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("could not build the guard role: %v\n%s", err, output)
	}
	return helper
}

// signInStandIn writes an executable `claude` with the body of a shell script into a new folder,
// and returns the folder.
func signInStandIn(t *testing.T, body string) string {
	t.Helper()
	dir := filepath.Join(claimTestRoot(t), "bin")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$1\" = setup-token ] || exit 3\n" + body
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newSignInAttemptRunner(t *testing.T, helper, path string, store *signInStoreDouble) (*Runner, *signInReports, string) {
	t.Helper()
	state := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: state, Limit: 1, RunID: runnerRun, HelperExecutable: helper,
		Env:  []string{"HOME=" + state, "PATH=" + path, "TERM=dumb"},
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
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
	return r, &signInReports{finished: make(chan *linkv1.SignInFinished, 1)}, state
}

func terminalBegin() *linkv1.BeginSignIn {
	return &linkv1.BeginSignIn{
		AttemptId: signInAttemptID, SignInId: signInTestID, Harness: claudeHarness,
		Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
	}
}

// requireNoAttemptFolders fails when a harness folder or a work folder of an attempt stayed (rule 27).
func requireNoAttemptFolders(t *testing.T, state string) {
	t.Helper()
	for _, pattern := range []string{filepath.Join(state, "harness-homes", "describe-*"), filepath.Join(state, "describe-*")} {
		if left, _ := filepath.Glob(pattern); len(left) != 0 {
			t.Fatalf("the attempt left %v behind", left)
		}
	}
}

// waitForOutput waits until the relayed output holds text.
func waitForOutput(t *testing.T, reports *signInReports, text string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(reports.text(t), text) {
		if time.Now().After(deadline) {
			t.Fatalf("the output never held %q: %q", text, reports.text(t))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTerminalSignInStoresTheMaskedToken checks rules 63, 64 and 74: `claude setup-token` runs in a
// pseudo-terminal under the guard, in a new harness folder; the owner's keys reach it in their
// order; the token is masked in every piece of relayed output; the token is stored with the attempt;
// and the harness folder goes with the attempt.
func TestTerminalSignInStoresTheMaskedToken(t *testing.T) {
	helper := buildSignInHelper(t)

	t.Run("the token is stored and never relayed", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		bin := signInStandIn(t, `printf 'Paste code here if prompted > '
IFS= read -r code
printf '\nhome=%s\nterm=%s\ncode=%s\ntty=' "$CLAUDE_CONFIG_DIR" "$TERM" "$code"
if [ -t 0 ] && [ -t 1 ]; then printf yes; else printf no; fi
printf '\nYour OAuth token (valid for 1 year):\n\nsk-ant-o'
sleep 0.3
printf '%s\n\nStore this token securely.\n' "at01-`+strings.TrimPrefix(signInScriptToken, "sk-ant-oat01-")+`"
`)
		r, reports, state := newSignInAttemptRunner(t, helper, bin+":/usr/bin:/bin", store)
		if got := r.BeginSignIn(terminalBegin(), reports.emit); got != actionDone {
			t.Fatalf("BeginSignIn answered %v", got)
		}
		// The second key arrives first and waits for the first.
		if got := r.SignInInput(&linkv1.SignInInput{AttemptId: signInAttemptID, Sequence: 2, Data: []byte("34\r")}); got != actionDone {
			t.Fatalf("the second input answered %v", got)
		}
		if got := r.SignInInput(&linkv1.SignInInput{AttemptId: signInAttemptID, Sequence: 1, Data: []byte("code-12")}); got != actionDone {
			t.Fatalf("the first input answered %v", got)
		}
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
			t.Fatalf("the attempt ended %v, want signed in; output %q", got, reports.text(t))
		}
		text := reports.text(t)
		for _, want := range []string{"code=code-1234", "term=xterm-256color", "tty=yes", "[redacted]", "Store this token securely.",
			"home=" + filepath.Join(state, "harness-homes", "describe-")} {
			if !strings.Contains(text, want) {
				t.Errorf("the output %q does not hold %q", text, want)
			}
		}
		if strings.Contains(text, "sk-ant-o") || strings.Contains(text, signInScriptToken[20:40]) {
			t.Fatalf("the relayed output holds the token: %q", text)
		}
		masked, puts, maskedFirst := store.state()
		if !slices.Contains(masked, signInScriptToken) {
			t.Fatalf("the filter learned %q, not the token", masked)
		}
		attempt := signInAttemptID
		want := &linkv1.PutSignInRequest{SignInId: signInTestID, AttemptId: &attempt,
			Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: signInScriptToken}}
		if len(puts) != 1 || !proto.Equal(puts[0], want) || !maskedFirst[0] {
			t.Fatalf("PutSignIn received %v, masked first %v", puts, maskedFirst)
		}
		requireNoAttemptFolders(t, state)
	})

	t.Run("a wrapped colored token is stored whole and never relayed", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		token := signInScriptToken + strings.Repeat("x", 32)
		bin := signInStandIn(t, `IFS= read -r code
printf 'Your OAuth token (valid for 1 year):\r\n'
printf '\033[38;5;150m%s\r\033[K' '`+token[:77]+`'
sleep 0.1
printf '\033[1C \033[38;5;150m%s\r\033[K\033[2B\033[1G\033[39mStore this token securely.\r\n' '`+token[77:]+`'
`)
		r, reports, state := newSignInAttemptRunner(t, helper, bin+":/usr/bin:/bin", store)
		r.BeginSignIn(terminalBegin(), reports.emit)
		r.SignInInput(&linkv1.SignInInput{AttemptId: signInAttemptID, Sequence: 1, Data: []byte("code\r")})
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
			t.Fatalf("the wrapped-token attempt ended %v", got)
		}
		masked, puts, maskedFirst := store.state()
		if len(puts) != 1 || puts[0].GetClaudeToken() != token || !maskedFirst[0] || !slices.Contains(masked, token) {
			t.Fatal("the complete wrapped token was not masked and stored once")
		}
		text := reports.text(t)
		if strings.Contains(text, token[:77]) || strings.Contains(text, token[77:]) {
			t.Fatal("a wrapped token fragment reached the website")
		}
		requireNoAttemptFolders(t, state)
	})

	waiting := `printf 'Paste code here if prompted > '
IFS= read -r code
`
	t.Run("a cancelled attempt", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		r, reports, state := newSignInAttemptRunner(t, helper, signInStandIn(t, waiting)+":/usr/bin:/bin", store)
		r.BeginSignIn(terminalBegin(), reports.emit)
		waitForOutput(t, reports, "Paste code here")
		if got := r.CancelSignIn(&linkv1.CancelSignIn{AttemptId: signInAttemptID}); got != actionDone {
			t.Fatalf("CancelSignIn answered %v", got)
		}
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_CANCELLED {
			t.Fatalf("the attempt ended %v, want cancelled", got)
		}
		if _, puts, _ := store.state(); len(puts) != 0 {
			t.Fatal("a cancelled attempt stored a sign-in")
		}
		requireNoAttemptFolders(t, state)
		if got := r.SignInInput(&linkv1.SignInInput{AttemptId: signInAttemptID, Sequence: 1, Data: []byte("x")}); got != actionFailed {
			t.Fatalf("an input to an ended attempt answered %v", got)
		}
	})

	t.Run("an attempt that runs out of time", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		r, reports, state := newSignInAttemptRunner(t, helper, signInStandIn(t, waiting)+":/usr/bin:/bin", store)
		r.signInAttempts.limit = 3 * time.Second
		r.BeginSignIn(terminalBegin(), reports.emit)
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_EXPIRED {
			t.Fatalf("the attempt ended %v, want expired", got)
		}
		requireNoAttemptFolders(t, state)
	})

	t.Run("a program that ends without a token", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		r, reports, _ := newSignInAttemptRunner(t, helper, signInStandIn(t, "printf 'OAuth error: denied\\n'\nexit 1\n")+":/usr/bin:/bin", store)
		r.BeginSignIn(terminalBegin(), reports.emit)
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER {
			t.Fatalf("the attempt ended %v, want other", got)
		}
		if _, puts, _ := store.state(); len(puts) != 0 || !strings.Contains(reports.text(t), "OAuth error: denied") {
			t.Fatalf("%d puts, output %q", len(puts), reports.text(t))
		}
	})

	t.Run("a machine without Claude Code", func(t *testing.T) {
		store := &signInStoreDouble{stored: true}
		r, reports, _ := newSignInAttemptRunner(t, helper, "/usr/bin:/bin", store)
		var guards int
		r.opts.StartGuard = func(context.Context, guardSpec) (*guardProcess, error) { guards++; return nil, errGuardStart }
		r.BeginSignIn(terminalBegin(), reports.emit)
		if got := reports.wait(t); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING || guards != 0 {
			t.Fatalf("the attempt ended %v after %d guards, want the harness missing", got, guards)
		}
	})
}

// TestExistingFolderSignIn checks rule 66: the client reads `.credentials.json` of the owner's folder
// or of a login folder once, masks its tokens first, and stores the document as this machine's
// session with the attempt.
func TestExistingFolderSignIn(t *testing.T) {
	const document = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-folder-access","refreshToken":"sk-ant-ort01-folder-refresh","expiresAt":1}}`
	folderBegin := func(folder *string) *linkv1.BeginSignIn {
		return &linkv1.BeginSignIn{
			AttemptId: signInAttemptID, SignInId: signInTestID, Harness: claudeHarness,
			Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, LoginFolder: folder,
		}
	}
	plant := func(t *testing.T, folder, text string) {
		t.Helper()
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, ".credentials.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		folder func(state string) *string
		text   string
		stored bool
		want   linkv1.SignInOutcome
	}{
		{"the owner's folder", func(string) *string { return nil }, document, true, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN},
		{"a login folder", func(state string) *string { return proto.String(filepath.Join(state, "work-login")) }, document, true, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN},
		{"a folder without a sign-in", func(state string) *string { return proto.String(filepath.Join(state, "empty")) }, "", true, linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER},
		{"a document without a token", func(string) *string { return nil }, `{"claudeAiOauth":{}}`, true, linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER},
		{"a sign-in that the server did not store", func(string) *string { return nil }, document, false, linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &signInStoreDouble{stored: tc.stored}
			r, reports, state := newSignInAttemptRunner(t, "", "/usr/bin:/bin", store)
			folder := tc.folder(state)
			if tc.text != "" {
				path := filepath.Join(state, ".claude")
				if folder != nil {
					path = *folder
				}
				plant(t, path, tc.text)
			}
			if got := r.BeginSignIn(folderBegin(folder), reports.emit); got != actionDone {
				t.Fatalf("BeginSignIn answered %v", got)
			}
			if got := reports.wait(t); got != tc.want {
				t.Fatalf("the attempt ended %v, want %v", got, tc.want)
			}
			masked, puts, maskedFirst := store.state()
			if tc.text != document {
				if len(puts) != 0 {
					t.Fatalf("a folder without a sign-in stored %v", puts)
				}
				return
			}
			if len(puts) != 1 || string(puts[0].GetSessionDocument()) != document || puts[0].GetAttemptId() != signInAttemptID ||
				puts[0].GetSignInId() != signInTestID || !maskedFirst[0] {
				t.Fatalf("PutSignIn received %v, masked first %v", puts, maskedFirst)
			}
			if !slices.Contains(masked, "sk-ant-oat01-folder-access") || !slices.Contains(masked, "sk-ant-ort01-folder-refresh") {
				t.Fatalf("the filter learned %q", masked)
			}
		})
	}
}

// TestClaudeFolderSessionCannotLaunch records issue 2099: a successful folder import stores a
// session document, but a Claude Code launch cannot use it. Keep it rejected until renewal can
// preserve the owner's sign-in in the original folder.
func TestClaudeFolderSessionCannotLaunch(t *testing.T) {
	const document = `{"claudeAiOauth":{"accessToken":"planted-access","refreshToken":"planted-refresh","expiresAt":1}}`
	store := &signInStoreDouble{stored: true}
	r, _, state := newSignInAttemptRunner(t, "", "/usr/bin:/bin", store)
	folder := filepath.Join(state, ".claude")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, claudeCredentialsName)
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	request := &linkv1.BeginSignIn{AttemptId: signInAttemptID, SignInId: signInTestID,
		Harness: claudeHarness, Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER}
	if got := r.folderSignIn(t.Context(), request); got != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
		t.Fatalf("the folder import ended %v", got)
	}
	_, puts, _ := store.state()
	if len(puts) != 1 || string(puts[0].GetSessionDocument()) != document || puts[0].GetClaudeToken() != "" {
		t.Fatalf("the folder import did not store only the session document: %v", puts)
	}
	fetcher := &signInFetcherDouble{reply: func(string) (*linkv1.GetSignInResponse, error) {
		return &linkv1.GetSignInResponse{Revision: 1,
			Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: puts[0].GetSessionDocument()}}, nil
	}}
	if signIn, err := fetchHarnessSignIn(t.Context(), fetcher, state, claudeHarness, signInTestID); err != acpSignedOut || signIn != nil {
		t.Fatalf("the copied Claude Code session must stay rejected: %v, %v", signIn, err)
	}
	if held, err := os.ReadFile(path); err != nil || string(held) != document {
		t.Fatalf("the owner's credentials changed: %v", err)
	}
}

// TestSignInAttemptAdmission checks the attempts that the runner refuses or takes again, and the
// order of the owner's keys.
func TestSignInAttemptAdmission(t *testing.T) {
	store := &signInStoreDouble{stored: true}
	r, reports, _ := newSignInAttemptRunner(t, "", "/usr/bin:/bin", store)
	for name, request := range map[string]*linkv1.BeginSignIn{
		"Codex":                {AttemptId: signInAttemptID, SignInId: signInTestID, Harness: codexHarness, Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL},
		"a device code":        {AttemptId: signInAttemptID, SignInId: signInTestID, Harness: claudeHarness, Method: linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE},
		"a terminal in folder": {AttemptId: signInAttemptID, SignInId: signInTestID, Harness: claudeHarness, Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, LoginFolder: proto.String("/tmp")},
		"a relative folder":    {AttemptId: signInAttemptID, SignInId: signInTestID, Harness: claudeHarness, Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, LoginFolder: proto.String("tmp")},
	} {
		if got := r.BeginSignIn(request, reports.emit); got != actionFailed {
			t.Errorf("%s answered %v, want failed", name, got)
		}
	}
	without, _, _ := newSignInAttemptRunner(t, "", "/usr/bin:/bin", store)
	without.opts.SignInStore = nil
	if got := without.BeginSignIn(terminalBegin(), reports.emit); got != actionFailed {
		t.Errorf("a runner without PutSignIn answered %v", got)
	}

	attempt := &signInAttempt{terminal: true, input: make(chan *linkv1.SignInInput, signInHeldInputs), next: 1, held: map[uint64]*linkv1.SignInInput{}}
	for _, step := range []struct {
		sequence uint64
		data     string
		ok       bool
	}{{3, "c", true}, {2, "b", true}, {1, "a", true}, {1, "a", true}, {4, "d", true}, {200, "z", false}} {
		if got := attempt.accept(&linkv1.SignInInput{Sequence: step.sequence, Data: []byte(step.data)}); got != step.ok {
			t.Fatalf("input %d answered %v", step.sequence, got)
		}
	}
	var order []string
	for len(attempt.input) > 0 {
		order = append(order, string((<-attempt.input).GetData()))
	}
	if strings.Join(order, "") != "abcd" {
		t.Fatalf("the program would receive %q, want abcd", order)
	}
}

// TestClaudeTokenScanner checks that the scanner holds back every byte that can begin a token until
// the token ends, so that the filter learns the whole token first.
func TestClaudeTokenScanner(t *testing.T) {
	var s claudeTokenScanner
	var relayed string
	push := func(piece string, final bool) string {
		out, token := s.push([]byte(piece), final)
		relayed += string(out)
		if strings.Contains(relayed, "sk-ant-oat") && token == "" && !s.found {
			t.Fatalf("a part of the token was released before it ended: %q", relayed)
		}
		return token
	}
	if push("token:\n sk-an", false) != "" || relayed != "token:\n " {
		t.Fatalf("relayed %q", relayed)
	}
	if push("t-oat01-"+signInScriptToken[13:40], false) != "" || relayed != "token:\n " {
		t.Fatalf("relayed %q", relayed)
	}
	if token := push(signInScriptToken[40:]+"\r\nStore this token securely.", false); token != signInScriptToken {
		t.Fatalf("found %q", token)
	}
	if strings.Contains(relayed, signInScriptToken) || !strings.Contains(relayed, "[redacted]") {
		t.Fatalf("the scanner did not redact the token: %q", relayed)
	}

	var short claudeTokenScanner
	if _, token := short.push([]byte("see sk-ant-oat01-short\n"), true); token != "" {
		t.Fatal("a short text was taken as the token")
	}
	var last claudeTokenScanner
	if _, token := last.push([]byte(signInScriptToken), false); token != "" {
		t.Fatal("a token was believed before it ended")
	}
	if _, token := last.push(nil, true); token != signInScriptToken {
		t.Fatalf("the token at the end of the output was %q", token)
	}
}

// The pinned setup-token program draws a long token on several colored terminal rows.
// No row is a complete credential, and none of its fragments may reach the website.
func TestClaudeTokenScannerWrappedTerminalOutput(t *testing.T) {
	token := "sk-ant-oat01-" + strings.Repeat("abcdefgh", 12)
	for _, columns := range []int{77, 18, 8} {
		var rendered strings.Builder
		rendered.WriteString("Your OAuth token (valid for 1 year):\r\n")
		for start := 0; start < len(token); start += columns {
			rendered.WriteString("\r\x1b[K\x1b[1C \x1b[38;5;150m")
			rendered.WriteString(token[start:min(start+columns, len(token))])
		}
		rendered.WriteString("\r\x1b[K\x1b[2B\x1b[1G\x1b[39mStore this token securely.\r\n")
		wire := strings.Repeat(rendered.String(), 2)
		for _, chunk := range []int{1, 17, len(wire)} {
			var scanner claudeTokenScanner
			var relayed strings.Builder
			var stored []string
			for start := 0; start < len(wire); start += chunk {
				out, found := scanner.push([]byte(wire[start:min(start+chunk, len(wire))]), false)
				relayed.Write(out)
				if found != "" {
					stored = append(stored, found)
					if found != token {
						t.Fatalf("columns %d, chunk %d: stored %d bytes, want the complete %d-byte token", columns, chunk, len(found), len(token))
					}
				}
			}
			out, found := scanner.push(nil, true)
			relayed.Write(out)
			if found != "" {
				stored = append(stored, found)
			}
			if len(stored) != 1 || stored[0] != token {
				t.Fatalf("columns %d, chunk %d: the complete token was not returned once", columns, chunk)
			}
			for start := 0; start < len(token); start += columns {
				fragment := token[start:min(start+columns, len(token))]
				if len(fragment) >= 8 && strings.Contains(relayed.String(), fragment) {
					t.Fatalf("columns %d, chunk %d: a displayed fragment escaped redaction", columns, chunk)
				}
			}
			if !strings.Contains(relayed.String(), "Store this token securely.") {
				t.Fatal("the scanner swallowed the instructions after the token")
			}
		}
	}
}

func TestClaudeTokenScannerRefusesIncompleteAndOversizedDisplays(t *testing.T) {
	for _, wire := range []string{
		signInScriptToken[:50] + "\r\x1b[K\x1b[1C " + signInScriptToken[50:],
		claudeTokenPrefix + strings.Repeat("x", claudeTokenLimit),
	} {
		var scanner claudeTokenScanner
		if out, token := scanner.push([]byte(wire), false); len(out) != 0 || token != "" {
			t.Fatal("the scanner released an unfinished credential")
		}
		if out, token := scanner.push(nil, true); token != "" || strings.Contains(string(out), "sk-ant-oat") {
			t.Fatal("the scanner accepted or exposed an incomplete or oversized credential")
		}
	}
	var scanner claudeTokenScanner
	out, token := scanner.push([]byte(claudeTokenPrefix+strings.Repeat("x", signInOutputLimit)), false)
	if token != "" || len(scanner.held) != 0 || string(out) != "[redacted]" {
		t.Fatal("the scanner did not bound the held credential display")
	}
	if out, token := scanner.push([]byte("another-private-fragment"), true); len(out) != 0 || token != "" {
		t.Fatal("the scanner released credential output after its limit")
	}
	var partial claudeTokenScanner
	partial.push([]byte("sk-ant-o"), false)
	if out, token := partial.push([]byte(strings.Repeat("\x1b[0m", signInOutputLimit/4)), false); token != "" ||
		len(partial.held) != 0 || string(out) != "[redacted]" {
		t.Fatal("the scanner did not bound a prefix split by terminal formatting")
	}
}
