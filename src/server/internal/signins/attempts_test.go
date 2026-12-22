package signins

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// recordedCommands is a link whose online machines are named. It keeps every command that a
// committed or aborted write enqueued, with its lifetime.
type recordedCommands struct {
	mu       sync.Mutex
	online   map[string]bool
	commands []recordedCommand
}

type recordedCommand struct {
	machineID string
	command   *linkv1.Command
	ttl       time.Duration
}

func (r *recordedCommands) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]machines.Presence{}
	for _, id := range ids {
		out[id] = machines.Presence{Held: r.online[id]}
	}
	return out, nil
}

func (r *recordedCommands) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, command *linkv1.Command, ttl time.Duration) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands = append(r.commands, recordedCommand{machineID: machineID, command: proto.Clone(command).(*linkv1.Command), ttl: ttl})
	return "command", nil
}

func (r *recordedCommands) last(t *testing.T) recordedCommand {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.commands) == 0 {
		t.Fatal("No command was enqueued.")
	}
	return r.commands[len(r.commands)-1]
}

func (r *recordedCommands) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.commands)
}

// attemptFixture is the fixture of the sign-ins with a link that records commands.
type attemptFixture struct {
	*fixture
	link *recordedCommands
}

func newAttemptFixture(t *testing.T, schema string) *attemptFixture {
	t.Helper()
	f := newFixture(t, schema)
	recorded := &recordedCommands{online: map[string]bool{}}
	f.service = NewService(Options{Store: f.store, Secrets: f.secrets, Registry: machines.NewRegistry(), Commands: recorded})
	return &attemptFixture{fixture: f, link: recorded}
}

func (f *attemptFixture) start(t *testing.T, signInID, machineID string, method lgtmv1.SignInMethod, folder *string) (*lgtmv1.SignInAttempt, error) {
	t.Helper()
	reply, err := f.service.StartMachineSignIn(t.Context(), request(f.fixture, &lgtmv1.StartMachineSignInRequest{
		SignInId: signInID, ClientId: machineID, Method: method, LoginFolder: folder,
	}))
	if err != nil {
		return nil, err
	}
	return reply.Msg.GetAttempt(), nil
}

// inLink runs a hook of the link's write.
func (f *attemptFixture) inLink(t *testing.T, hook func(ctx context.Context, tx *store.Tx) error) {
	t.Helper()
	if err := f.store.Write(t.Context(), hook); err != nil {
		t.Fatalf("The link's write failed: %v", err)
	}
}

func (f *attemptFixture) settleBegin(t *testing.T, machineID string, begin recordedCommand, outcome link.SettlementOutcome) {
	t.Helper()
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleBeginSignIn(ctx, tx, link.Settlement{MachineID: machineID, Command: begin.command, Outcome: outcome})
	})
}

func (f *attemptFixture) report(t *testing.T, machineID string, event *linkv1.Event) {
	t.Helper()
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		switch {
		case event.GetSignInOutput() != nil:
			return f.service.ApplySignInOutput(ctx, tx, machineID, event)
		default:
			return f.service.ApplySignInFinished(ctx, tx, machineID, event)
		}
	})
}

func output(attemptID string, offset uint64, data string) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_SignInOutput{SignInOutput: &linkv1.SignInOutput{
		AttemptId: attemptID, Offset: offset, Data: []byte(data),
	}}}
}

func finished(attemptID string, outcome linkv1.SignInOutcome) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
		AttemptId: attemptID, Outcome: outcome,
	}}}
}

// attemptOf returns the attempt that the watch shows for a sign-in.
func (f *attemptFixture) attemptOf(t *testing.T, signInID string) *lgtmv1.SignInAttempt {
	t.Helper()
	for _, s := range f.snapshot(t) {
		if s.GetId() == signInID {
			return s.GetAttempt()
		}
	}
	t.Fatal("The watch does not show the sign-in.")
	return nil
}

func (f *attemptFixture) requireState(t *testing.T, signInID string, want lgtmv1.SignInAttemptState) {
	t.Helper()
	if got := f.attemptOf(t, signInID).GetState(); got != want {
		t.Fatalf("The watch shows the attempt %v, want %v.", got, want)
	}
}

func (f *attemptFixture) outputOf(attemptID string) string {
	pieces, _ := f.service.outputs.since(attemptID, 0)
	var text strings.Builder
	for _, p := range pieces {
		text.Write(p.data)
	}
	return text.String()
}

func TestBeginSettlementRestartsAttemptExpiry(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_begin_settlement_expiry")
	machine := f.addMachine(t, "studio", HarnessClaude)
	f.link.online[machine] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")
	attempt, err := f.start(t, signIn.GetId(), machine, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_in_attempts SET expires_at = clock_timestamp() - interval '1 second' WHERE id = $1`, attempt.GetId())
		return err
	}); err != nil {
		t.Fatal(err)
	}

	f.settleBegin(t, machine, f.link.last(t), link.OutcomeDone)
	settled := f.attemptOf(t, signIn.GetId())
	if settled.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER ||
		time.Until(settled.GetExpiresAt().AsTime()) < 14*time.Minute {
		t.Fatalf("The settled attempt is %v, want a waiting attempt with a fresh 15-minute expiry.", settled)
	}
	if ended, err := f.service.SweepExpiredAttempts(t.Context()); err != nil || ended != 0 {
		t.Fatalf("The expiry sweep ended %d freshly settled attempts: %v", ended, err)
	}
}

// Rules 51, 63, 64 and 74: "Sign in here" sends BeginSignIn with the terminal method, the page's
// keys travel as SignInInput, the relayed output is kept in memory, the token arrives with
// PutSignIn and the attempt and becomes the sign-in's token in OpenBao only, and SignInFinished
// ends the attempt as signed in.
func TestTerminalAttemptStoresTheToken(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_terminal")
	studio := f.addMachine(t, "studio", HarnessClaude)
	laptop := f.addMachine(t, "laptop", HarnessClaude)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")

	attempt, err := f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatalf("StartMachineSignIn failed: %v", err)
	}
	if attempt.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_STARTING || attempt.GetClientId() != studio ||
		time.Until(attempt.GetExpiresAt().AsTime()) < 14*time.Minute {
		t.Fatalf("The new attempt is %v, want starting on the machine for 15 minutes.", attempt)
	}
	begin := f.link.last(t)
	sent := begin.command.GetBeginSignIn()
	if begin.machineID != studio || begin.ttl != 15*time.Minute || sent.GetAttemptId() != attempt.GetId() ||
		sent.GetSignInId() != signIn.GetId() || sent.GetHarness() != HarnessClaude ||
		sent.GetMethod() != linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL || sent.LoginFolder != nil {
		t.Fatalf("The machine got %v for %s, want BeginSignIn of the attempt with the terminal method.", begin.command, begin.ttl)
	}
	if !link.ValidBeginSignIn(sent) {
		t.Fatal("The link refuses the BeginSignIn that the service sends.")
	}
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_STARTING)
	_, err = f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	requireCode(t, err, connect.CodeAlreadyExists)

	f.settleBegin(t, studio, begin, link.OutcomeDone)
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER)

	const address = "https://claude.example/authorize?state=example"
	prompt := "Paste code here."
	reported := output(attempt.GetId(), 0, prompt)
	reported.GetSignInOutput().AuthorizationUrl = address
	f.report(t, studio, reported)
	f.report(t, studio, reported)
	f.report(t, laptop, output(attempt.GetId(), uint64(len(prompt)), "another machine's piece\n"))
	pieces, _ := f.service.outputs.since(attempt.GetId(), 0)
	if len(pieces) != 1 || string(pieces[0].data) != prompt || pieces[0].authorizationURL != address {
		t.Fatalf("The kept output is %v, want one copy of the attempt's prompt and complete address.", pieces)
	}

	if _, err := f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{
		AttemptId: attempt.GetId(), Sequence: 1, Cols: 43, Rows: 19,
	})); err != nil {
		t.Fatalf("Resizing the terminal errored: %v", err)
	}
	resize := f.link.last(t).command.GetSignInInput()
	if resize.GetSequence() != 1 || resize.GetCols() != 43 || resize.GetRows() != 19 || len(resize.GetData()) != 0 {
		t.Fatalf("The machine got %v, want the terminal size as SignInInput 1.", resize)
	}

	const pasted = "code#state-of-the-owner"
	if _, err := f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{
		AttemptId: attempt.GetId(), Sequence: 2, Data: []byte(pasted + "\r"), AuthorizationCode: true,
	})); err != nil {
		t.Fatalf("SendSignInInput failed: %v", err)
	}
	input := f.link.last(t)
	if input.machineID != studio || input.ttl != 2*time.Minute || input.command.GetSignInInput().GetSequence() != 2 ||
		string(input.command.GetSignInInput().GetData()) != pasted+"\r" || !input.command.GetSignInInput().GetAuthorizationCode() {
		t.Fatalf("The machine got %v, want the authorization code as SignInInput 2.", input.command)
	}
	_, err = f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{AttemptId: attempt.GetId(), Data: []byte("x")}))
	requireCode(t, err, connect.CodeInvalidArgument)

	// A piece that reached the server unmasked is scrubbed when the token arrives.
	f.report(t, studio, output(attempt.GetId(), uint64(len(prompt)), "Your token: "+firstToken+"\n"))
	put := func(machineID string, document *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
		attemptID := attempt.GetId()
		document.SignInId, document.AttemptId = signIn.GetId(), &attemptID
		return f.receive(t, machineID, document)
	}
	token := &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: firstToken}
	_, err = put(laptop, &linkv1.PutSignInRequest{Document: token})
	requireCode(t, err, connect.CodeFailedPrecondition)
	_, err = put(studio, &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"a":1}`)}})
	requireCode(t, err, connect.CodeFailedPrecondition)
	reply, err := put(studio, &linkv1.PutSignInRequest{Document: token})
	if err != nil || !reply.GetStored() || reply.GetRevision() != 1 {
		t.Fatalf("PutSignIn with the attempt returned %v, %v, want stored at revision 1.", reply, err)
	}
	if got, _ := f.secrets.get(tokenName(signIn.GetId())); got != firstToken {
		t.Fatal("OpenBao does not hold the token of the attempt as the sign-in's token.")
	}
	if strings.Contains(f.outputOf(attempt.GetId()), firstToken) {
		t.Fatal("The kept output still holds the token after it was stored.")
	}
	shown := f.snapshot(t)[0]
	if shown.GetMachines()[0].GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED {
		t.Fatalf("The sign-in shows %v on a machine after its token arrived, want not checked.", shown.GetMachines()[0].GetState())
	}

	commands := f.link.count()
	if _, err := f.service.CancelMachineSignIn(t.Context(), request(f.fixture, &lgtmv1.CancelMachineSignInRequest{AttemptId: attempt.GetId()})); err != nil {
		t.Fatal(err)
	}
	if f.link.count() != commands {
		t.Fatal("A cancellation after storage sent a command to the machine.")
	}
	f.report(t, studio, finished(attempt.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN)
	_, err = put(studio, &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: secondToken}})
	requireCode(t, err, connect.CodeFailedPrecondition)
	_, err = f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{
		AttemptId: attempt.GetId(), Sequence: 3, Data: []byte("late"),
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)

	dump := f.dump(t)
	for _, secret := range []string{firstToken, pasted} {
		if strings.Contains(dump, secret) {
			t.Fatalf("A row of the database holds %q.", secret)
		}
	}
}

// Rules 66 and 68: "Use my existing sign-in" sends BeginSignIn with the method of an existing
// folder, and the document that the machine read becomes that machine's session.
func TestExistingFolderAttemptStoresTheSession(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_folder")
	studio := f.addMachine(t, "studio", HarnessCodex)
	laptop := f.addMachine(t, "laptop", HarnessCodex)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessCodex, "Folder", "")
	folder := "/logins/codex-work"

	attempt, err := f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, &folder)
	if err != nil {
		t.Fatalf("StartMachineSignIn failed: %v", err)
	}
	begin := f.link.last(t)
	if got := begin.command.GetBeginSignIn(); got.GetMethod() != linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER ||
		got.GetLoginFolder() != folder || !link.ValidBeginSignIn(got) {
		t.Fatalf("The machine got %v, want BeginSignIn with the login folder.", begin.command)
	}
	_, err = f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{
		AttemptId: attempt.GetId(), Sequence: 1, Data: []byte("keys"),
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)

	attemptID := attempt.GetId()
	document := codexSession("folderAccessTokenOfTheOwner")
	_, err = f.receive(t, studio, &linkv1.PutSignInRequest{SignInId: signIn.GetId(), AttemptId: &attemptID,
		Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: firstToken}})
	requireCode(t, err, connect.CodeFailedPrecondition)
	reply, err := f.receive(t, studio, &linkv1.PutSignInRequest{SignInId: signIn.GetId(), AttemptId: &attemptID,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document}})
	if err != nil || !reply.GetStored() || reply.GetRevision() != 1 {
		t.Fatalf("PutSignIn with the attempt returned %v, %v, want stored at revision 1.", reply, err)
	}
	if got, _ := f.secrets.get(sessionName(signIn.GetId(), studio)); got != string(document) {
		t.Fatal("OpenBao does not hold the document as the machine's session.")
	}
	if _, held := f.secrets.get(tokenName(signIn.GetId())); held {
		t.Fatal("A session of one machine became a token of every machine.")
	}
	states := map[string]lgtmv1.SignInMachineState{}
	for _, m := range f.snapshot(t)[0].GetMachines() {
		states[m.GetClientId()] = m.GetState()
	}
	if states[studio] != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED ||
		states[laptop] != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION {
		t.Fatalf("The machines show %v, want not checked on the machine and no session on the other.", states)
	}
	f.report(t, studio, finished(attempt.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN)
	if strings.Contains(f.dump(t), "folderAccessToken") {
		t.Fatal("A row of the database holds the session's token.")
	}
}

func TestClaudeExistingFolderAttemptIsRefused(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_claude_folder")
	studio := f.addMachine(t, "studio", HarnessClaude)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")
	for _, folder := range []*string{nil, proto.String("/logins/claude")} {
		_, err := f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, folder)
		requireCode(t, err, connect.CodeFailedPrecondition)
		if !strings.Contains(err.Error(), "Claude Code") || !strings.Contains(err.Error(), "terminal") {
			t.Fatalf("The refusal does not explain how to sign Claude Code in: %v", err)
		}
	}
	if f.link.count() != 0 || f.attemptOf(t, signIn.GetId()) != nil {
		t.Fatal("A refused folder import created an attempt or sent a command.")
	}
}

func TestAntigravityExistingFolderAttemptIsOffered(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_antigravity_folder")
	studio := f.addMachine(t, "studio", HarnessAntigravity)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessAntigravity, "Personal", "")
	if _, err := f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, nil); err != nil {
		t.Fatalf("The Antigravity folder import was refused: %v", err)
	}
	if got := f.link.last(t).command.GetBeginSignIn(); got.GetHarness() != HarnessAntigravity ||
		got.GetMethod() != linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER {
		t.Fatalf("The machine got %v, want an Antigravity folder import.", got)
	}
}

// Rules 50, 51, 56 and 57: the refusals of StartMachineSignIn, and each way an attempt ends.
func TestAttemptRefusalsAndEnds(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_ends")
	studio := f.addMachine(t, "studio", HarnessClaude, HarnessCodex)
	bare := f.addMachine(t, "bare")
	offline := f.addMachine(t, "offline", HarnessClaude)
	f.link.online[studio], f.link.online[bare] = true, true
	claude := f.add(t, HarnessClaude, "Personal", "")
	codex := f.add(t, HarnessCodex, "Codex", "")
	terminal := lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL

	relative, unclean, folder := "owner/.claude", "/home/owner/../.claude", "/home/owner/.claude"
	for _, refused := range []struct {
		name      string
		signInID  string
		machineID string
		method    lgtmv1.SignInMethod
		folder    *string
		code      connect.Code
	}{
		{"an unknown sign-in", "0190a000-0000-7000-8000-00000000abcd", studio, terminal, nil, connect.CodeNotFound},
		{"an unknown machine", claude.GetId(), "0190a000-0000-7000-8000-00000000abce", terminal, nil, connect.CodeNotFound},
		{"an offline machine", claude.GetId(), offline, terminal, nil, connect.CodeFailedPrecondition},
		{"a machine without the harness", claude.GetId(), bare, terminal, nil, connect.CodeFailedPrecondition},
		{"a Codex sign-in with the terminal", codex.GetId(), studio, terminal, nil, connect.CodeFailedPrecondition},
		{"a Claude Code sign-in with the device code", claude.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil, connect.CodeFailedPrecondition},
		{"no method", claude.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_UNSPECIFIED, nil, connect.CodeInvalidArgument},
		{"a terminal with a folder", claude.GetId(), studio, terminal, &folder, connect.CodeInvalidArgument},
		{"a relative folder", claude.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, &relative, connect.CodeInvalidArgument},
		{"an unclean folder", claude.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, &unclean, connect.CodeInvalidArgument},
	} {
		_, err := f.start(t, refused.signInID, refused.machineID, refused.method, refused.folder)
		if connect.CodeOf(err) != refused.code {
			t.Fatalf("%s returned %v, want the code %s.", refused.name, err, refused.code)
		}
	}
	if f.link.count() != 0 {
		t.Fatal("A refused attempt sent a command.")
	}

	// The machine reports signed in without having stored a sign-in: the attempt failed.
	first, err := f.start(t, claude.GetId(), studio, terminal, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.settleBegin(t, studio, f.link.last(t), link.OutcomeDone)
	f.report(t, studio, finished(first.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_FAILED)

	// The owner cancels: the attempt ends at once, and the machine gets CancelSignIn.
	second, err := f.start(t, claude.GetId(), studio, terminal, nil)
	if err != nil {
		t.Fatalf("A new attempt after an ended one was refused: %v", err)
	}
	if _, err := f.service.CancelMachineSignIn(t.Context(), request(f.fixture, &lgtmv1.CancelMachineSignInRequest{AttemptId: second.GetId()})); err != nil {
		t.Fatalf("CancelMachineSignIn failed: %v", err)
	}
	cancel := f.link.last(t)
	if cancel.machineID != studio || cancel.ttl != 2*time.Minute || cancel.command.GetCancelSignIn().GetAttemptId() != second.GetId() {
		t.Fatalf("The machine got %v, want CancelSignIn of the attempt.", cancel.command)
	}
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED)
	f.report(t, studio, finished(second.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER))
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED)
	_, err = f.service.CancelMachineSignIn(t.Context(), request(f.fixture, &lgtmv1.CancelMachineSignInRequest{AttemptId: "0190a000-0000-7000-8000-00000000abcd"}))
	requireCode(t, err, connect.CodeNotFound)

	// A BeginSignIn that expired unanswered ends the attempt as expired.
	if _, err := f.start(t, claude.GetId(), studio, terminal, nil); err != nil {
		t.Fatal(err)
	}
	f.settleBegin(t, studio, f.link.last(t), link.OutcomeExpired)
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_EXPIRED)

	// A new run of the client holds no program of the earlier run.
	if _, err := f.start(t, claude.GetId(), studio, terminal, nil); err != nil {
		t.Fatal(err)
	}
	f.settleBegin(t, studio, f.link.last(t), link.OutcomeDone)
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: studio, PreviousRunID: "run-1", RunID: "run-1"})
	})
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER)
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: studio, PreviousRunID: "run-1", RunID: "run-2"})
	})
	f.requireState(t, claude.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_FAILED)

	// The removal of the machine removes its attempts.
	if _, err := f.start(t, claude.GetId(), studio, terminal, nil); err != nil {
		t.Fatal(err)
	}
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error { return f.service.MachineRemoved(ctx, tx, studio) })
	if got := f.attemptOf(t, claude.GetId()); got != nil {
		t.Fatalf("The watch shows %v after the machine was removed, want no attempt.", got)
	}
}

func code(attemptID, url, userCode string, expires time.Time) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_SignInCode{SignInCode: &linkv1.SignInCode{
		AttemptId: attemptID, VerificationUrl: url, UserCode: userCode, ExpiresAt: timestamppb.New(expires),
	}}}
}

func (f *attemptFixture) reportCode(t *testing.T, machineID string, event *linkv1.Event) {
	t.Helper()
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplySignInCode(ctx, tx, machineID, event)
	})
}

// Rules 50 to 55 and 58 of sprint B: the device sign-in of Codex. StartMachineSignIn sends
// BeginSignIn with the device code, SignInCode of the attempt's machine shows the address and the
// code until the attempt ends, the session arrives with PutSignIn and the attempt and becomes this
// machine's session only, and a second attempt replaces the session and hands it to the living
// agents after their turn (rule 21), while the first session of a machine restarts no agent.
func TestDeviceCodeAttemptStoresTheSession(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_device")
	studio := f.addMachine(t, "studio", HarnessCodex)
	laptop := f.addMachine(t, "laptop", HarnessCodex)
	f.link.online[studio] = true
	var handedOver []string
	f.service.SetSecretChanged(func(_ context.Context, _ *store.Tx, id string) error {
		handedOver = append(handedOver, id)
		return nil
	})
	signIn := f.add(t, HarnessCodex, "ChatGPT", "")
	requireCredentialRevision := func(want int64) {
		t.Helper()
		var got int64
		err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, "SELECT revision FROM sign_ins WHERE id=$1", signIn.GetId()).Scan(&got)
		})
		if err != nil || got != want {
			t.Fatalf("The account credential revision is %d, want %d: %v", got, want, err)
		}
	}
	device := lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE

	folder := "/home/owner/.codex"
	_, err := f.start(t, signIn.GetId(), studio, device, &folder)
	requireCode(t, err, connect.CodeInvalidArgument)
	attempt, err := f.start(t, signIn.GetId(), studio, device, nil)
	if err != nil {
		t.Fatalf("StartMachineSignIn with the device code failed: %v", err)
	}
	begin := f.link.last(t)
	sent := begin.command.GetBeginSignIn()
	if begin.machineID != studio || begin.ttl != 15*time.Minute || sent.GetAttemptId() != attempt.GetId() ||
		sent.GetHarness() != HarnessCodex || sent.GetMethod() != linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE ||
		sent.LoginFolder != nil || !link.ValidBeginSignIn(sent) {
		t.Fatalf("The machine got %v for %s, want BeginSignIn of the attempt with the device code.", begin.command, begin.ttl)
	}

	const address, userCode = "https://auth.openai.com/codex/device", "ABCD-1234"
	expires := time.Now().Add(10 * time.Minute).Truncate(time.Microsecond)
	f.reportCode(t, laptop, code(attempt.GetId(), address, "OTHER-0000", expires))
	if shown := f.attemptOf(t, signIn.GetId()); shown.UserCode != nil || shown.VerificationUrl != nil {
		t.Fatalf("The watch shows %v after another machine's code, want no code.", shown)
	}
	f.reportCode(t, studio, code(attempt.GetId(), address, userCode, expires))
	f.settleBegin(t, studio, begin, link.OutcomeDone)
	shown := f.attemptOf(t, signIn.GetId())
	if shown.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER ||
		shown.GetVerificationUrl() != address || shown.GetUserCode() != userCode || !shown.GetExpiresAt().AsTime().Equal(expires) {
		t.Fatalf("The watch shows %v, want the address, the code and its expiry while it waits for the owner.", shown)
	}
	_, err = f.service.SendSignInInput(t.Context(), request(f.fixture, &lgtmv1.SendSignInInputRequest{
		AttemptId: attempt.GetId(), Sequence: 1, Data: []byte("keys"),
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)

	put := func(attemptID string, document *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
		document.SignInId, document.AttemptId = signIn.GetId(), &attemptID
		return f.receive(t, studio, document)
	}
	_, err = put(attempt.GetId(), &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: firstToken}})
	requireCode(t, err, connect.CodeFailedPrecondition)
	_, err = put(attempt.GetId(), &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"a":1}`)}})
	requireCode(t, err, connect.CodeInvalidArgument)
	reply, err := put(attempt.GetId(), &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_SessionDocument{
		SessionDocument: codexSession("deviceAccessOfTheOwner"),
	}})
	if err != nil || !reply.GetStored() || reply.GetRevision() != 1 {
		t.Fatalf("PutSignIn with the attempt returned %v, %v, want stored at revision 1.", reply, err)
	}
	if got, _ := f.secrets.get(sessionName(signIn.GetId(), studio)); got != string(codexSession("deviceAccessOfTheOwner")) {
		t.Fatal("OpenBao does not hold the document as the machine's session.")
	}
	if len(handedOver) != 0 {
		t.Fatalf("The first session of a machine was handed to living agents %v, want none.", handedOver)
	}
	requireCredentialRevision(1)
	states := map[string]lgtmv1.SignInMachineState{}
	for _, m := range f.snapshot(t)[0].GetMachines() {
		states[m.GetClientId()] = m.GetState()
	}
	if states[studio] != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED ||
		states[laptop] != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION {
		t.Fatalf("The machines show %v, want not checked on the machine and no session on the other.", states)
	}
	f.report(t, studio, finished(attempt.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	shown = f.attemptOf(t, signIn.GetId())
	if shown.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN || shown.UserCode != nil || shown.VerificationUrl != nil {
		t.Fatalf("The watch shows %v, want signed in without the code.", shown)
	}
	// A late code of an ended attempt changes nothing.
	f.reportCode(t, studio, code(attempt.GetId(), address, "LATE-0001", expires))
	if shown := f.attemptOf(t, signIn.GetId()); shown.UserCode != nil {
		t.Fatalf("The watch shows %v after a late code, want no code.", shown)
	}

	// Rule 58: a new attempt on a machine that has a session replaces it when it succeeds.
	second, err := f.start(t, signIn.GetId(), studio, device, nil)
	if err != nil {
		t.Fatalf("A second device sign-in on the machine was refused: %v", err)
	}
	f.reportCode(t, studio, code(second.GetId(), address, "WXYZ-9876", expires))
	reply, err = put(second.GetId(), &linkv1.PutSignInRequest{Document: &linkv1.PutSignInRequest_SessionDocument{
		SessionDocument: codexSession("replacedAccessOfTheOwner"),
	}})
	if err != nil || !reply.GetStored() || reply.GetRevision() != 2 {
		t.Fatalf("PutSignIn of the second attempt returned %v, %v, want stored at revision 2.", reply, err)
	}
	if got, _ := f.secrets.get(sessionName(signIn.GetId(), studio)); got != string(codexSession("replacedAccessOfTheOwner")) {
		t.Fatal("OpenBao does not hold the replaced session.")
	}
	if len(handedOver) != 1 || handedOver[0] != signIn.GetId() {
		t.Fatalf("The replaced session was handed to living agents %v, want once for the sign-in.", handedOver)
	}
	requireCredentialRevision(2)
	dump := f.dump(t)
	for _, secret := range []string{"deviceAccessOfTheOwner", "replacedAccessOfTheOwner"} {
		if strings.Contains(dump, secret) {
			t.Fatalf("A row of the database holds %q.", secret)
		}
	}
}

// Rules 53, 56 and 57: the bounds of SignInCode, a code that expires before the attempt, and a
// cancelled device sign-in that forgets its code and stores no session.
func TestDeviceCodeBoundsAndEnds(t *testing.T) {
	t.Parallel()
	valid := &linkv1.SignInCode{
		AttemptId: "0190a000-0000-7000-8000-00000000abcd", VerificationUrl: "https://auth.openai.com/codex/device",
		UserCode: "ABCD-1234", ExpiresAt: timestamppb.Now(),
	}
	if !link.ValidSignInCode(valid) {
		t.Fatal("The link refuses a valid SignInCode.")
	}
	for name, change := range map[string]func(c *linkv1.SignInCode){
		"no attempt":         func(c *linkv1.SignInCode) { c.AttemptId = "" },
		"an http address":    func(c *linkv1.SignInCode) { c.VerificationUrl = "http://auth.openai.com/codex/device" },
		"no host":            func(c *linkv1.SignInCode) { c.VerificationUrl = "https:///codex/device" },
		"a user in the host": func(c *linkv1.SignInCode) { c.VerificationUrl = "https://owner@auth.openai.com/codex" },
		"a long address":     func(c *linkv1.SignInCode) { c.VerificationUrl = "https://auth.openai.com/" + strings.Repeat("a", 490) },
		"no code":            func(c *linkv1.SignInCode) { c.UserCode = "" },
		"a long code":        func(c *linkv1.SignInCode) { c.UserCode = strings.Repeat("A", 33) },
		"a space in a code":  func(c *linkv1.SignInCode) { c.UserCode = "ABCD 1234" },
		"no expiry":          func(c *linkv1.SignInCode) { c.ExpiresAt = nil },
	} {
		bad := proto.Clone(valid).(*linkv1.SignInCode)
		change(bad)
		if link.ValidSignInCode(bad) {
			t.Fatalf("The link accepts a SignInCode with %s.", name)
		}
	}

	f := newAttemptFixture(t, "signins_attempt_device_ends")
	studio := f.addMachine(t, "studio", HarnessCodex)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessCodex, "ChatGPT", "")
	device := lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE

	// A code that already expired ends what the watch shows, and the attempt no longer blocks.
	first, err := f.start(t, signIn.GetId(), studio, device, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.reportCode(t, studio, code(first.GetId(), "https://auth.openai.com/codex/device", "OLD-0001", time.Now().Add(-time.Second)))
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_EXPIRED)
	attemptID := first.GetId()
	_, err = f.receive(t, studio, &linkv1.PutSignInRequest{SignInId: signIn.GetId(), AttemptId: &attemptID,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("tooLate")}})
	requireCode(t, err, connect.CodeFailedPrecondition)

	// The owner cancels a waiting device sign-in: the code goes, and no session is stored.
	second, err := f.start(t, signIn.GetId(), studio, device, nil)
	if err != nil {
		t.Fatalf("A new attempt after an expired code was refused: %v", err)
	}
	f.reportCode(t, studio, code(second.GetId(), "https://auth.openai.com/codex/device", "NEW-0002", time.Now().Add(10*time.Minute)))
	if _, err := f.service.CancelMachineSignIn(t.Context(), request(f.fixture, &lgtmv1.CancelMachineSignInRequest{AttemptId: second.GetId()})); err != nil {
		t.Fatalf("CancelMachineSignIn failed: %v", err)
	}
	if got := f.link.last(t).command.GetCancelSignIn().GetAttemptId(); got != second.GetId() {
		t.Fatalf("The machine got CancelSignIn of %q, want the attempt.", got)
	}
	shown := f.attemptOf(t, signIn.GetId())
	if shown.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED || shown.UserCode != nil {
		t.Fatalf("The watch shows %v, want cancelled without the code.", shown)
	}
	if strings.Contains(f.dump(t), "NEW-0002") {
		t.Fatal("A row of the database still holds the code of a cancelled attempt.")
	}
	if _, held := f.secrets.get(sessionName(signIn.GetId(), studio)); held {
		t.Fatal("A cancelled or expired device sign-in left a session.")
	}
}

func TestFailedAttemptShowsTheVendorDiagnostic(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_vendor_diagnostic")
	studio := f.addMachine(t, "studio", HarnessCodex)
	f.link.online[studio] = true
	signIn := f.add(t, HarnessCodex, "Work", "")
	attempt, err := f.start(t, signIn.GetId(), studio, lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil)
	if err != nil {
		t.Fatal(err)
	}
	const message = "Device approval was refused for [redacted]."
	event := finished(attempt.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER)
	event.GetSignInFinished().ErrorMessage = message
	f.report(t, studio, event)
	got := f.attemptOf(t, signIn.GetId())
	if got.GetState() != lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_FAILED || got.GetErrorMessage() != message {
		t.Fatal("the failed attempt did not publish the vendor's screened message")
	}
}
