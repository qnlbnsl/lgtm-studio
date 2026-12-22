package link

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The sign-ins of stage 2, part 6, on the link: the commands of an attempt, its reports, and the two
// calls beside the stream.

const (
	signInLinkID      = "5f0c3a52-8e1b-4d7a-9c2e-0b1d2e3f4a5b"
	signInLinkAttempt = "6a1d4b63-9f2c-4e8b-8d3f-1c2e3f4a5b6c"
	signInLinkToken   = "sk-ant-oat01-linktesttokenlinktesttokenlinktesttoken"
)

// TestSignInCommandShapes checks the link's admission of BeginSignIn, SignInInput and CancelSignIn,
// and optionalSignInID of StartAgent and DescribeHarness.
func TestSignInCommandShapes(t *testing.T) {
	t.Parallel()
	folder := "/srv/logins/claude-work"
	for _, tc := range []struct {
		name    string
		command *linkv1.Command
		kind    runnerKind
	}{
		{"terminal", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil), runnerSignIn},
		{"existing_folder", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, nil), runnerSignIn},
		{"login_folder", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, &folder), runnerSignIn},
		{"terminal_with_folder", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, &folder), 0},
		{"relative_folder", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, proto.String("work/.claude")), 0},
		{"unclean_folder", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, proto.String("/srv/logins/../root")), 0},
		{"no_method", beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_UNSPECIFIED, nil), 0},
		{"uppercase_attempt", signInCommand(&linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: "6A1D4B63-9F2C-4E8B-8D3F-1C2E3F4A5B6C", SignInId: signInLinkID, Harness: "claude",
			Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
		}}), 0},
		{"no_harness", signInCommand(&linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: signInLinkAttempt, SignInId: signInLinkID, Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
		}}), 0},
		{"input", signInInput(1, []byte("code\r")), runnerSignInInput},
		{"input_without_sequence", signInInput(0, []byte("code\r")), 0},
		{"empty_input", signInInput(1, nil), 0},
		{"long_input", signInInput(1, make([]byte, 4097)), 0},
		{"cancel", cancelSignIn(signInLinkAttempt), runnerSignInCancel},
		{"cancel_without_attempt", cancelSignIn(""), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kind, err := runnerCommandKind(tc.command)
			if tc.kind != 0 && (err != nil || kind != tc.kind) {
				t.Fatalf("a valid command was refused: kind %d, %v", kind, err)
			}
			if tc.kind == 0 && !errors.Is(err, ErrInvalidCommand) {
				t.Fatalf("an invalid command was admitted as kind %d", kind)
			}
		})
	}

	t.Run("optional_sign_in", func(t *testing.T) {
		t.Parallel()
		for id, want := range map[string]bool{
			signInLinkID:                           true,
			"5F0C3A52-8E1B-4D7A-9C2E-0B1D2E3F4A5B": false,
			"5f0c3a52-8e1b-4d7a-9c2e":              false,
			"":                                     false,
		} {
			if got := optionalSignInID(&id); got != want {
				t.Errorf("optionalSignInID(%q) = %v, want %v", id, got, want)
			}
		}
		if !optionalSignInID(nil) {
			t.Error("an absent sign-in was refused")
		}
		describe := &linkv1.Command{Id: testCommandID, Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{
			Harness: "claude", SignInId: proto.String("not-a-sign-in"),
		}}}
		if _, err := runnerCommandKind(describe); !errors.Is(err, ErrInvalidCommand) {
			t.Error("a description with a malformed sign-in was admitted")
		}
	})
}

// signInCommand wraps one arm of a sign-in command.
func signInCommand[Action interface {
	*linkv1.Command_BeginSignIn | *linkv1.Command_SignInInput | *linkv1.Command_CancelSignIn
}](action Action) *linkv1.Command {
	command := &linkv1.Command{Id: testCommandID}
	switch action := any(action).(type) {
	case *linkv1.Command_BeginSignIn:
		command.Action = action
	case *linkv1.Command_SignInInput:
		command.Action = action
	case *linkv1.Command_CancelSignIn:
		command.Action = action
	}
	return command
}

func beginSignIn(method linkv1.SignInMethod, folder *string) *linkv1.Command {
	return signInCommand(&linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
		AttemptId: signInLinkAttempt, SignInId: signInLinkID, Harness: "claude", Method: method, LoginFolder: folder,
	}})
}

func signInInput(sequence uint64, data []byte) *linkv1.Command {
	return signInCommand(&linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{AttemptId: signInLinkAttempt, Sequence: sequence, Data: data}})
}

func cancelSignIn(attempt string) *linkv1.Command {
	return signInCommand(&linkv1.Command_CancelSignIn{CancelSignIn: &linkv1.CancelSignIn{AttemptId: attempt}})
}

// signInRunnerDouble records the sign-in commands that reach the runner.
type signInRunnerDouble struct {
	begun   []*linkv1.BeginSignIn
	inputs  []*linkv1.SignInInput
	cancels []*linkv1.CancelSignIn
	emit    runner.SignInEmitter
}

func (d *signInRunnerDouble) BeginSignIn(request *linkv1.BeginSignIn, emit runner.SignInEmitter) linkv1.CommandOutcome {
	d.begun, d.emit = append(d.begun, request), emit
	return outcomeDone
}

func (d *signInRunnerDouble) SignInInput(request *linkv1.SignInInput) linkv1.CommandOutcome {
	d.inputs = append(d.inputs, request)
	return outcomeFailed
}

func (d *signInRunnerDouble) CancelSignIn(request *linkv1.CancelSignIn) linkv1.CommandOutcome {
	d.cancels = append(d.cancels, request)
	return outcomeDone
}

// TestSignInCommandsReachTheRunner checks that each command reaches its call of the runner with the
// fenced emitter of required reports, and that the runner's outcome is the command's.
func TestSignInCommandsReachTheRunner(t *testing.T) {
	t.Parallel()
	var emitted []*linkv1.Event
	required := requiredEmitter(func(_ context.Context, event *linkv1.Event) (uint64, error) {
		emitted = append(emitted, event)
		return uint64(len(emitted)), nil
	})
	double := &signInRunnerDouble{}
	h := &commandHandler{runner: runnerCommandOptions{signIns: double}, required: required}
	if got := h.signInOutcome(beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil), runnerSignIn); got != outcomeDone {
		t.Fatalf("BeginSignIn answered %v, want the runner's done", got)
	}
	if len(double.begun) != 1 || double.begun[0].GetAttemptId() != signInLinkAttempt || double.emit == nil {
		t.Fatalf("the runner received %v", double.begun)
	}
	if n, err := double.emit(t.Context(), &linkv1.Event{}); n != 1 || err != nil || len(emitted) != 1 {
		t.Fatal("the attempt's emitter is not the fenced emitter of required reports")
	}
	if got := h.signInOutcome(signInInput(1, []byte("x")), runnerSignInInput); got != outcomeFailed || len(double.inputs) != 1 {
		t.Fatalf("SignInInput answered %v after %d inputs, want the runner's failed", got, len(double.inputs))
	}
	cancel := cancelSignIn(signInLinkAttempt)
	if got := h.signInOutcome(cancel, runnerSignInCancel); got != outcomeDone || len(double.cancels) != 1 {
		t.Fatalf("CancelSignIn answered %v", got)
	}

	without := &commandHandler{required: required}
	if got := without.signInOutcome(cancel, runnerSignInCancel); got != outcomeUnsupported {
		t.Fatalf("a client without a runner answered %v, want unsupported", got)
	}
}

// TestSignInReportsAreScreened checks the bounds of SignInOutput and SignInFinished, and that the
// filter refuses a piece of output that holds a secret, both when it is numbered and when it is
// replayed (rule 74).
func TestSignInReportsAreScreened(t *testing.T) {
	t.Parallel()
	output := func(offset uint64, data string) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInOutput{SignInOutput: &linkv1.SignInOutput{
			AttemptId: signInLinkAttempt, Offset: offset, Data: []byte(data),
		}}}
	}
	finished := func(attempt string, outcome linkv1.SignInOutcome) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
			AttemptId: attempt, Outcome: outcome,
		}}}
	}
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	filter := NewOutgoingFilter()
	filter.AddSecrets(signInLinkToken)

	sprint5RequireAppend(t, store, filter, output(0, "Paste code here > \x1b[1m[redacted]\x1b[0m\r\n"), 1)
	sprint5RequireAppend(t, store, filter, finished(signInLinkAttempt, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN), 2)

	for name, event := range map[string]*linkv1.Event{
		"empty output":         output(0, ""),
		"output past 64 KiB":   output(64<<10-3, "four"),
		"a piece over 16 KiB":  output(0, string(make([]byte, 16385))),
		"output of no attempt": {HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInOutput{SignInOutput: &linkv1.SignInOutput{Data: []byte("x")}}},
		"no outcome":           finished(signInLinkAttempt, linkv1.SignInOutcome_SIGN_IN_OUTCOME_UNSPECIFIED),
		"an unknown outcome":   finished(signInLinkAttempt, 6),
		"end of no attempt":    finished("", linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER),
	} {
		if n, err := store.appendFilteredReport(t.Context(), filter, event); !errors.Is(err, errInvalidReport) || n != 0 {
			t.Errorf("%s was numbered %d with %v, want a refusal", name, n, err)
		}
	}
	if n, err := store.appendFilteredReport(t.Context(), filter, output(0, "token "+signInLinkToken)); !errors.Is(err, errStaleOutputFilter) || n != 0 {
		t.Fatalf("output that holds the token was numbered %d with %v", n, err)
	}

	// A numbered piece that a later secret matches waits at replay instead of leaving.
	rows, err := store.Read(1, 1)
	if err != nil || len(rows) != 1 {
		t.Fatal("the numbered output is missing")
	}
	event, err := decodeNumberedReport(1, rows[0].Payload)
	if err != nil || !filter.reportTextSafe(event.ProtoReflect()) {
		t.Fatalf("clean output is not safe to replay: %v", err)
	}
	filter.AddSecrets("Paste code")
	if filter.reportTextSafe(event.ProtoReflect()) {
		t.Fatal("output that holds a secret learned later is safe to replay")
	}
}

// signInCallServer answers GetSignIn and PutSignIn beside the stream.
type signInCallServer struct {
	fakeCallServer
	mu      sync.Mutex
	gets    []string
	nonces  []string
	pending int
	puts    []*linkv1.PutSignInRequest
	reply   *linkv1.GetSignInResponse
}

func (f *signInCallServer) GetSignIn(_ context.Context, request *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	f.mu.Lock()
	f.gets = append(f.gets, request.Msg.GetSignInId())
	f.nonces = append(f.nonces, request.Msg.RenewalId)
	wait := len(f.gets) <= f.pending
	f.mu.Unlock()
	if err := f.record(request.Header().Get(linkTokenHeader)); err != nil {
		return nil, err
	}
	if wait {
		return connect.NewResponse(&linkv1.GetSignInResponse{RenewalPending: true}), nil
	}
	return connect.NewResponse(proto.CloneOf(f.reply)), nil
}

func (f *signInCallServer) PutSignIn(_ context.Context, request *connect.Request[linkv1.PutSignInRequest]) (*connect.Response[linkv1.PutSignInResponse], error) {
	f.mu.Lock()
	f.puts = append(f.puts, proto.CloneOf(request.Msg))
	f.mu.Unlock()
	if err := f.record(request.Header().Get(linkTokenHeader)); err != nil {
		return nil, err
	}
	return connect.NewResponse(&linkv1.PutSignInResponse{Revision: 1, Stored: true}), nil
}

// boundSignInCalls binds a caller to the fake for one run, as Run does.
func boundSignInCalls(t *testing.T, fake *signInCallServer, filter *OutgoingFilter) *Calls {
	t.Helper()
	previous := newCallLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return fake, nil, nil }
	t.Cleanup(func() { newCallLinkClient = previous })
	calls := NewCalls()
	t.Cleanup(calls.bindRun(enroll.Server{}, sprint5ID(12), filter))
	return calls
}

// TestGetSignInFetchesBesideTheStream checks Calls.GetSignIn: the current stream's token, the
// canonical sign-in, and a refusal of a reply without material.
func TestGetSignInFetchesBesideTheStream(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &signInCallServer{reply: &linkv1.GetSignInResponse{Revision: 2, Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: signInLinkToken}}}
		calls := boundSignInCalls(t, fake, nil)
		calls.setToken("token-one")
		response, err := calls.GetSignIn(t.Context(), signInLinkID)
		if err != nil || response.GetClaudeToken() != signInLinkToken || response.GetRevision() != 2 {
			t.Fatalf("GetSignIn returned %v, %v", response, err)
		}
		if got := fake.seen(); len(got) != 1 || got[0] != "token-one" || fake.gets[0] != signInLinkID {
			t.Fatalf("the call presented %q for %q", got, fake.gets)
		}
		if _, err := calls.GetSignIn(t.Context(), "5F0C3A52-8E1B-4D7A-9C2E-0B1D2E3F4A5B"); !errors.Is(err, ErrCallRefused) || len(fake.seen()) != 1 {
			t.Fatalf("a malformed sign-in was sent: %v", err)
		}
		fake.reply = &linkv1.GetSignInResponse{Revision: 2}
		if _, err := calls.GetSignIn(t.Context(), signInLinkID); !errors.Is(err, ErrCallRefused) {
			t.Fatalf("a reply without material was accepted: %v", err)
		}
	})
}

// TestPutSignInCarriesItsSecret checks Calls.PutSignIn: a token that the filter knows still leaves,
// because the call carries it to the server on purpose, and a request outside its bounds never
// leaves.
func TestPutSignInCarriesItsSecret(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &signInCallServer{}
		filter := NewOutgoingFilter()
		filter.AddSecrets(signInLinkToken)
		calls := boundSignInCalls(t, fake, filter)
		calls.setToken("token-one")
		attempt := signInLinkAttempt
		request := &linkv1.PutSignInRequest{SignInId: signInLinkID, AttemptId: &attempt,
			Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: signInLinkToken}}
		response, err := calls.PutSignIn(t.Context(), request)
		if err != nil || !response.GetStored() || len(fake.puts) != 1 || !proto.Equal(fake.puts[0], request) {
			t.Fatalf("PutSignIn returned %v, %v after %d calls", response, err, len(fake.puts))
		}
		for name, bad := range map[string]*linkv1.PutSignInRequest{
			"no document":        {SignInId: signInLinkID},
			"a token with space": {SignInId: signInLinkID, Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: "two words"}},
			"an empty session":   {SignInId: signInLinkID, Document: &linkv1.PutSignInRequest_SessionDocument{}},
			"a large session":    {SignInId: signInLinkID, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: make([]byte, 32769)}},
			"a malformed attempt": {SignInId: signInLinkID, AttemptId: proto.String("attempt"),
				Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte("{}")}},
			"no sign-in": {Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte("{}")}},
		} {
			if _, err := calls.PutSignIn(t.Context(), bad); !errors.Is(err, ErrCallRefused) {
				t.Errorf("%s: %v, want a refusal", name, err)
			}
		}
		if len(fake.puts) != 1 {
			t.Fatalf("%d requests outside their bounds were sent", len(fake.puts)-1)
		}
	})
}

func TestSignInAuthorizationAddressIsScreened(t *testing.T) {
	t.Parallel()
	const address = "https://claude.example/authorize?state=example"
	filter := NewOutgoingFilter()
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInOutput{SignInOutput: &linkv1.SignInOutput{
		AttemptId: signInLinkAttempt, Data: []byte("Authorization prompt."), AuthorizationUrl: address,
	}}}
	screened, err := filter.screenRunnerReport(event)
	if err != nil || screened.GetSignInOutput().GetAuthorizationUrl() != address {
		t.Fatalf("The authorization address was lost: %v.", err)
	}
	filter.AddSecrets("state=example")
	if _, err := filter.screenRunnerReport(event); !errors.Is(err, errStaleOutputFilter) {
		t.Fatalf("An address that contains a registered secret was accepted: %v.", err)
	}
	if filter.reportTextSafe(screened.ProtoReflect()) {
		t.Fatal("The address that contains a secret learned later is safe to replay.")
	}
}

func TestGetSignInWaitsForRenewal(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		f := &signInCallServer{pending: 2, reply: &linkv1.GetSignInResponse{Revision: 2, Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: signInLinkToken}}}
		calls := boundSignInCalls(t, f, nil)
		calls.setToken("token-one")
		got, err := calls.GetSignIn(t.Context(), signInLinkID)
		if err != nil || got.GetRevision() != 2 || len(f.nonces) != 3 || len(f.nonces[0]) != 32 || f.nonces[0] != f.nonces[1] || f.nonces[1] != f.nonces[2] {
			t.Fatalf("failed to await one renewal: %v", err)
		}
	})
}
