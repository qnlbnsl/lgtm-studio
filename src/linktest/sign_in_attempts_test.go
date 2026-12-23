package linktest

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired check of a sign-in attempt with the terminal method (stage 2, part 6, rules 51, 63,
// 64 and 74; part of check G10). The real server and the real runner run against a real
// PostgreSQL and the server's test OpenBao. A scripted `claude` plays `claude setup-token`; no
// test runs the real Claude Code. The owner starts "Sign in here", the page follows the program's
// output, the owner's code reaches the program, and the token that the program prints becomes the
// sign-in's token without appearing in the relayed output, the database or the runner's log.

// pairedSignInToken is the token that the scripted program prints. It has the form that the
// runner's scanner reads: the versioned prefix and at least 78 characters.
const pairedSignInToken = "sk-ant-oat01-PairedCheckTokenThatMustNeverLeave_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// pairedSetupToken is the scripted `claude`: it answers the harness scan with a version, and
// plays `claude setup-token` on a terminal.
const pairedSetupToken = `#!/bin/sh
if [ "$1" = --version ]; then
    printf '2.0.0 (Claude Code)\n'
    exit 0
fi
[ "$1" = setup-token ] || exit 3
printf '\033]8;id=fixture;https://claude.example/authorize\007Sign-in\033]8;;\007\nPaste code here if prompted > '
IFS= read -r code
printf '\nsize='
stty size
printf 'code=%s\nYour OAuth token (valid for 1 year):\n\n%s\n\nStore this token securely.\n' "$code" "` + pairedSignInToken + `"
`

// rawLog keeps every line that the runner writes to its log, and passes each to the diagnostics.
type rawLog struct {
	mu   sync.Mutex
	text bytes.Buffer
	next *diagnostics
}

func (l *rawLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.text.Write(p)
	l.mu.Unlock()
	return l.next.Write(p)
}

func (l *rawLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// keyed returns a request with a new request key, as the website sends each change.
func keyed[T any](msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	return req
}

// signInsOf returns the sign-ins that a new watch shows.
func signInsOf(t *testing.T, signIns lgtmv1connect.SignInServiceClient) []*webv1.SignIn {
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := signIns.WatchSignIns(ctx, connect.NewRequest(&webv1.WatchSignInsRequest{}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	return watch.Msg().GetAll().GetSignIns()
}

// Building the real runner and the stand-in takes most of this check's time; the attempt itself
// takes a few seconds.
func TestSignInAttemptThroughTheTerminal(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	page := server.Clients(t)
	signIns := lgtmv1connect.NewSignInServiceClient(copyProjectHTTPClient(server.HTTPClient), server.URL)
	log := &rawLog{next: new(diagnostics)}
	opts := newClient(t, log.next)
	opts.Stderr = log

	home := opts.Getenv("HOME")
	scripts, bin := filepath.Join(home, "scripts"), filepath.Join(home, "bin")
	for _, dir := range []string{scripts, bin} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a folder of the runner's home.")
		}
	}
	if os.WriteFile(filepath.Join(bin, "claude"), []byte(pairedSetupToken), 0o700) != nil {
		t.Fatal("Could not install the scripted claude.")
	}
	homeOnly := opts.Getenv
	opts.Getenv = func(name string) string {
		if name == "PATH" {
			return bin + ":/usr/bin:/bin"
		}
		return homeOnly(name)
	}
	attachSprintFiveRunner(&opts, sprintSixTools(t, scripts, nil))

	// The runner joins the server itself: PutSignIn travels beside the stream, which the test
	// relay does not pass through.
	machineID := join(t, page, opts, server.URL)
	approve(t, page, machineID, "Sign-in machine")
	startRunner(t, opts)
	waitFor(t, 30*time.Second, "the machine online with Claude Code", func() bool {
		rows, _ := snapshot(t, page)
		for _, row := range rows {
			if row.GetId() == machineID && row.GetState() == webv1.RunnerState_RUNNER_STATE_ONLINE && row.GetHarnessesScanned() {
				return slices.ContainsFunc(row.GetHarnesses(), func(h *webv1.InstalledHarness) bool { return h.GetHarness() == "claude" })
			}
		}
		return false
	})

	added, err := signIns.AddSignIn(t.Context(), keyed(&webv1.AddSignInRequest{Harness: "claude", Name: "Personal"}))
	if err != nil {
		t.Fatalf("AddSignIn failed: %v", err)
	}
	signInID := added.Msg.GetSignIn().GetId()
	started, err := signIns.StartMachineSignIn(t.Context(), keyed(&webv1.StartMachineSignInRequest{
		SignInId: signInID, RunnerId: machineID, Method: webv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
	}))
	if err != nil {
		t.Fatalf("StartMachineSignIn failed: %v", err)
	}
	attemptID := started.Msg.GetAttempt().GetId()

	// The page follows the output until the attempt ends.
	var mu sync.Mutex
	var shown bytes.Buffer
	var address string
	followed := make(chan error, 1)
	go func() {
		ctx, cancel := fixtureContext(t, time.Minute)
		defer cancel()
		stream, err := signIns.FollowSignInOutput(ctx, connect.NewRequest(&webv1.FollowSignInOutputRequest{AttemptId: attemptID}))
		if err != nil {
			followed <- err
			return
		}
		defer stream.Close()
		for stream.Receive() {
			piece := stream.Msg()
			mu.Lock()
			if piece.GetAuthorizationUrl() != "" {
				address = piece.GetAuthorizationUrl()
			}
			// The page drops what it already showed, as followOutput of the website does.
			if start, end := uint64(shown.Len()), piece.GetOffset()+uint64(len(piece.GetData())); end > start {
				skip := uint64(0)
				if start > piece.GetOffset() {
					skip = start - piece.GetOffset()
				}
				shown.Write(piece.GetData()[skip:])
			}
			mu.Unlock()
		}
		followed <- stream.Err()
	}()
	output := func() string {
		mu.Lock()
		defer mu.Unlock()
		return shown.String()
	}
	waitFor(t, 30*time.Second, "the program's prompt on the page", func() bool { return strings.Contains(output(), "Paste code here") })

	mu.Lock()
	gotAddress := address
	mu.Unlock()
	if gotAddress != "https://claude.example/authorize" {
		t.Fatalf("The page received the authorization address %q.", gotAddress)
	}
	if _, err := signIns.SendSignInInput(t.Context(), keyed(&webv1.SendSignInInputRequest{
		AttemptId: attemptID, Sequence: 1, Cols: 43, Rows: 19,
	})); err != nil {
		t.Fatalf("Resizing the sign-in terminal errored: %v", err)
	}
	if _, err := signIns.SendSignInInput(t.Context(), keyed(&webv1.SendSignInInputRequest{
		AttemptId: attemptID, Sequence: 2, Data: []byte("code-1234\r"), AuthorizationCode: true,
	})); err != nil {
		t.Fatalf("SendSignInInput failed: %v", err)
	}
	var signIn *webv1.SignIn
	deadline := time.Now().Add(fixtureWait(t, 30*time.Second))
	for signIn.GetAttempt().GetState() != webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN {
		if time.Now().After(deadline) {
			t.Fatalf("The attempt is %v, want signed in; the page shows %q.", signIn.GetAttempt(), output())
		}
		time.Sleep(50 * time.Millisecond)
		for _, s := range signInsOf(t, signIns) {
			if s.GetId() == signInID {
				signIn = s
			}
		}
	}
	if err := receive(t, followed, "the end of the followed output"); err != nil {
		t.Fatalf("FollowSignInOutput ended with %v, want the end of the attempt.", err)
	}
	text := output()
	for _, want := range []string{"code=[redacted]", "size=19 43", "Store this token securely."} {
		if !strings.Contains(text, want) {
			t.Fatalf("The page's output %q does not hold %q.", text, want)
		}
	}
	if strings.Contains(text, "sk-ant-oat01") || strings.Contains(text, "code-1234") {
		t.Fatal("The page's output holds a secret.")
	}
	if len(signIn.GetMachines()) != 1 || signIn.GetMachines()[0].GetState() == webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
		t.Fatalf("The sign-in shows %v, want a token that serves the machine.", signIn.GetMachines())
	}

	db := openObserver(t, server)
	if !scalar[bool](t, db, "SELECT has_token AND revision = 1 FROM sign_ins WHERE id = $1", signInID) {
		t.Fatal("The sign-in does not hold its first token.")
	}
	if scalar[int64](t, db, "SELECT count(*) FROM sign_ins s WHERE s::text LIKE '%' || $1 || '%'", pairedSignInToken) != 0 ||
		scalar[int64](t, db, "SELECT count(*) FROM sign_in_attempts a WHERE a::text LIKE '%' || $1 || '%'", pairedSignInToken) != 0 ||
		scalar[int64](t, db, "SELECT count(*) FROM link_commands WHERE position(convert_to($1, 'UTF8') IN coalesce(payload, ''::bytea)) > 0",
			pairedSignInToken) != 0 {
		t.Fatal("A row of the database holds the token.")
	}
	// The owner's code travels in a command, whose payload goes when the command settles.
	waitFor(t, 15*time.Second, "the settled input to leave the command table", func() bool {
		return scalar[int64](t, db, "SELECT count(*) FROM link_commands WHERE position(convert_to('code-1234', 'UTF8') IN coalesce(payload, ''::bytea)) > 0") == 0
	})
	if strings.Contains(log.String(), pairedSignInToken) {
		t.Fatal("The runner's log holds the token.")
	}
}
