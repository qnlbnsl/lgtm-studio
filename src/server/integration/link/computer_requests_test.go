package linktest

import (
	"testing"

	"connectrpc.com/connect"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	api "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The requests to add a desktop's computer, through the served calls and the join of a real runner.
func TestComputerRequests(t *testing.T) {
	requirePostgres(t)
	ctx := t.Context()
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	address := server.URL
	page, _ := networkPage(t, address)
	c := api.NewRunnerServiceClient(page, address)
	host := runnertest.HostKey(ctx)
	if len(host) != 32 {
		t.Skip("this computer has no identity")
	}
	query := func(again bool) (*web.RequestRunnerInvitationResponse, error) {
		r, err := c.RequestRunnerInvitation(ctx, connect.NewRequest(&web.RequestRunnerInvitationRequest{HostName: "desk", HostKey: host, Again: again}))
		if err != nil {
			return nil, err
		}
		return r.Msg, nil
	}
	if _, err := query(false); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal("signed-out request", connect.CodeOf(err))
	}
	if _, err := c.ListRunnerInvitations(ctx, connect.NewRequest(&web.ListRunnerInvitationsRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal("signed-out list", connect.CodeOf(err))
	}
	if _, err := c.ApproveRunnerInvitation(ctx, connect.NewRequest(&web.ApproveRunnerInvitationRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal("signed-out approval", connect.CodeOf(err))
	}
	if _, err := c.CancelRunnerInvitation(ctx, connect.NewRequest(&web.CancelRunnerInvitationRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal("signed-out cancellation", connect.CodeOf(err))
	}
	signin, err := api.NewSessionServiceClient(page, address).SignIn(ctx, connect.NewRequest(&web.SignInRequest{Password: fixturePassword}))
	if err != nil || signin.Msg.GetResult() != web.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatal("signin", err)
	}
	get := func(again bool) *web.RequestRunnerInvitationResponse {
		r, e := query(again)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	list := func() []*web.RunnerInvitation {
		r, e := c.ListRunnerInvitations(ctx, connect.NewRequest(&web.ListRunnerInvitationsRequest{}))
		if e != nil {
			t.Fatal(e)
		}
		return r.Msg.Invitations
	}
	approve := func(id string) (string, error) {
		r, e := c.ApproveRunnerInvitation(ctx, connect.NewRequest(&web.ApproveRunnerInvitationRequest{Id: id, Name: "desk", RunsPreviews: true}))
		if e != nil {
			return "", e
		}
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("cache policy %s", r.Header().Get("Cache-Control"))
		}
		return r.Msg.Token, nil
	}
	cancel := func(id string) error {
		_, e := c.CancelRunnerInvitation(ctx, connect.NewRequest(&web.CancelRunnerInvitationRequest{Id: id}))
		return e
	}
	a := get(false).GetInvitation().GetId()
	if a == "" || len(list()) != 1 || get(true).GetInvitation().GetId() != a {
		t.Fatal("request not stable")
	}
	keyedRequest := connect.NewRequest(&web.ApproveRunnerInvitationRequest{Id: a, Name: "desk", RunsPreviews: true})
	keyedRequest.Header().Set("Lgtm-Request-Key", "computer-request")
	if _, e := c.ApproveRunnerInvitation(ctx, keyedRequest); connect.CodeOf(e) != connect.CodeInvalidArgument {
		t.Fatal("request-key refusal", connect.CodeOf(e))
	}
	old, err := approve(a)
	if err != nil {
		t.Fatal(err)
	}
	if err = cancel(a); err != nil {
		t.Fatal(err)
	}
	if err = cancel(a); err != nil {
		t.Fatal(err)
	}
	if err = runnertest.Join(ctx, newClient(t, new(diagnostics)), address, old); err == nil {
		t.Fatal("canceled token joined")
	}
	if get(false).GetInvitation().GetState() != web.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED {
		t.Fatal("cancel lost")
	}
	if _, err = approve(a); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("late approval", err)
	}
	b := get(true).GetInvitation().GetId()
	if b == a || b == "" || len(list()) != 1 || list()[0].Id != b {
		t.Fatal("request again")
	}
	tok, err := approve(b)
	if err != nil {
		t.Fatal(err)
	}
	id := joinWithToken(t, newClient(t, new(diagnostics)), address, tok)
	rows, ok := runnerSnapshot(ctx, c)
	if !ok || len(rows) != 1 || rows[0].Id != id || rows[0].RunsAgents || rows[0].RunsTests || !rows[0].RunsPreviews || rows[0].Name != "desk" {
		t.Fatal("roles or machine mismatch")
	}
	if len(list()) != 0 || get(false).RunnerId != id {
		t.Fatal("machine lookup")
	}
	if err = cancel(b); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("joined cancel", err)
	}
	_, err = c.RemoveRunner(ctx, connect.NewRequest(&web.RemoveRunnerRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if get(false).GetInvitation().GetState() != web.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED {
		t.Fatal("removed host auto-requested")
	}
	pending := get(true).GetInvitation().GetId()
	other := join(t, c, newClient(t, new(diagnostics)), address)
	if get(false).RunnerId != other {
		t.Fatal("runner not recognized")
	}
	if requests := list(); len(requests) != 0 {
		t.Errorf("an ordinary join left the requests %v", requests)
	}
	if _, err := approve(pending); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("approving the request of a machine gives %v", err)
	}
}
