package link

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func setMachineRoles(t *testing.T, f *presenceFixture, machine string, agents, tests bool) {
	t.Helper()
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine); err != nil {
			return err
		}
		_, err := f.r.SetRoles(ctx, tx, machine, agents, tests, false, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryChecksRolesAfterClaim(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, make([]byte, 32), "changing roles")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	cursor := new(commandCursor)
	for _, tc := range []struct {
		name                   string
		command                *linkv1.Command
		agents, tests, allowed bool
	}{
		{"sign-in input", &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 1, Data: []byte("fixture"),
		}}}, false, true, false},
		{"runner without workflow verification", &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: &linkv1.RunAction{
			RunId: actionRun, CheckoutPath: "/work/trees/lead", Commit: strings.Repeat("a", 40),
			File: ".github/workflows/ci.yml", WorkflowSha256: strings.Repeat("b", 64), Branch: "lgtm/shop",
		}}}, true, true, false},
		{"machine scan", scanAction(), false, true, true},
		{"stop test", &linkv1.Command{Action: &linkv1.Command_StopTestJob{StopTestJob: &linkv1.StopTestJob{JobId: revisionFourItem}}}, false, true, true},
		{"stop after test role revoked", &linkv1.Command{Action: &linkv1.Command_StopTestJob{StopTestJob: &linkv1.StopTestJob{JobId: revisionFourItem}}}, true, false, true},
		{"list after test role revoked", &linkv1.Command{Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
			JobId: revisionFourItem, RunId: actionRun, SuiteKey: "unit", Os: "linux", TreeId: strings.Repeat("a", 40),
			SourceBytes: 1, SourceSha256: make([]byte, 32), Definition: "{}", Scope: linkv1.TestScope_TEST_SCOPE_ALL,
		}}}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the machine fixture and its state.
			setMachineRoles(t, f, m.ID, true, true)
			row := seedClaimRow(t, f, m.ID, tc.command, time.Now().Add(time.Minute))
			command := claimAt(t, f, m.ID, stream.ID, cursor)
			row.requireFrame(t, command, 1)
			setMachineRoles(t, f, m.ID, tc.agents, tc.tests)
			wrote := false
			sent, err := f.state.sendClaimed(t.Context(), m.ID, stream.ID, command, func(context.Context) error {
				wrote = true
				return nil
			})
			if err != nil || sent != tc.allowed || wrote != tc.allowed {
				t.Fatalf("sent %v, wrote %v, error %v, want delivery %v", sent, wrote, err, tc.allowed)
			}
			if !tc.allowed && !storetest.Scalar[bool](t, f.obs, `SELECT policy_refused AND outcome = 'failed'
				AND payload IS NULL AND NOT dispatched FROM link_commands WHERE id=$1`, row.id) {
				t.Fatal("the refused command was not settled and cleared")
			}
		})
	}
}

// The fixture stands in for the test job store, which authorizes the exact
// machine, job and tree before it releases any bytes.
type assignedSource struct {
	TestSources
	machine, job, tree string
}

func (a assignedSource) SendTestSource(_ context.Context, machine, job, tree string, send func(*linkv1.GetTestSourceResponse) error) error {
	if machine != a.machine || job != a.job || tree != a.tree {
		return connect.NewError(connect.CodePermissionDenied, errors.New("unassigned source"))
	}
	return send(&linkv1.GetTestSourceResponse{Part: &linkv1.GetTestSourceResponse_Data{Data: []byte("fixture")}})
}

func TestTestOnlyLinkRejectsAgentCallsAndCanDownloadAssignedSource(t *testing.T) {
	t.Parallel()
	f := newHandshakeFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "test runner")
	f.approve(t, m.ID)
	a := assignedSource{machine: m.ID, job: revisionFourItem, tree: strings.Repeat("e", 40)}
	if err := f.state.RegisterPart(PartHooks{TestSources: a}); err != nil {
		t.Fatal(err)
	}
	f.svc.SetGetPushToken(func(context.Context, *store.Tx, string, *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error) {
		return &linkv1.GetPushTokenResponse{}, nil
	})
	client := f.wire(t, handshakeWireOptions{})
	peer := startHandshake(t, client, nil)
	hello := helloFrame(m.ID, LinkRevision, 1)
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	token := requireWelcome(t, peer).GetConnectionToken()
	ctx := t.Context()
	push := connect.NewRequest(&linkv1.GetPushTokenRequest{FolderId: revisionFourItem})
	push.Header().Set(linkTokenHeader, token)
	if _, err := f.svc.GetPushToken(ctx, push); err != nil {
		t.Fatalf("agent host did not reach the push provider: %v", err)
	}
	// Keep the same connection token. Every call must see the current roles.
	setMachineRoles(t, f.presenceFixture, m.ID, false, true)
	denied := func(name string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s returned %v, want permission denied", name, err)
		}
	}
	_, err := f.svc.GetPushToken(ctx, push)
	denied("push credentials", err)
	login := connect.NewRequest(&linkv1.GetSignInRequest{SignInId: signInRecord})
	login.Header().Set(linkTokenHeader, token)
	_, err = f.svc.GetSignIn(ctx, login)
	denied("sign-in", err)
	save := connect.NewRequest(&linkv1.PutSignInRequest{SignInId: signInRecord, Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: "fixture"}})
	save.Header().Set(linkTokenHeader, token)
	_, err = f.svc.PutSignIn(ctx, save)
	denied("sign-in write", err)
	secrets := connect.NewRequest(&linkv1.GetStartSecretsRequest{AgentId: revisionFourAgent, StartId: revisionFourStart})
	secrets.Header().Set(linkTokenHeader, token)
	_, err = f.svc.GetStartSecrets(ctx, secrets)
	denied("start secrets", err)
	backups := connect.NewRequest(&linkv1.ListSessionBackupTargetsRequest{})
	backups.Header().Set(linkTokenHeader, token)
	_, err = f.svc.ListSessionBackupTargets(ctx, backups)
	denied("backup targets", err)
	agentStream := client.Serve(ctx)
	agentStream.RequestHeader().Set(linkTokenHeader, token)
	defer agentStream.CloseResponse()
	if err := agentStream.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}}); err != nil {
		t.Fatal(err)
	}
	_, err = agentStream.Receive()
	denied("agent service stream", err)

	download := func(job string) error {
		req := connect.NewRequest(&linkv1.GetTestSourceRequest{JobId: job, TreeId: a.tree})
		req.Header().Set(linkTokenHeader, token)
		stream, err := client.GetTestSource(ctx, req)
		if err != nil {
			return err
		}
		defer stream.Close()
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return err
			}
			return errors.New("empty archive response")
		}
		if string(stream.Msg().GetData()) != "fixture" {
			t.Fatal("the test runner received the wrong archive")
		}
		return nil
	}
	if err := download(a.job); err != nil {
		t.Fatalf("the test runner could not download an assigned source: %v", err)
	}
	denied("another job", download(revisionFourAgent))
	setMachineRoles(t, f.presenceFixture, m.ID, true, false)
	denied("source after test role removal", download(a.job))
}
