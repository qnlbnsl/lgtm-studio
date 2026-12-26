package machines_test

import (
	"path/filepath"
	"sync"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type inviteEnv struct {
	*tokEnv
	service *machines.Service
}

func newInviteEnv(t *testing.T) *inviteEnv {
	t.Helper()
	e := newTokEnv(t, loopbackURL)
	return &inviteEnv{tokEnv: e, service: machines.NewService(e.s, nil, e.reg, e.tokens)}
}

func (e *inviteEnv) request(t *testing.T, host []byte, again bool) *lgtmv1.RequestRunnerInvitationResponse {
	t.Helper()
	reply, err := e.service.RequestRunnerInvitation(t.Context(), connect.NewRequest(&lgtmv1.RequestRunnerInvitationRequest{
		HostName: "desk", HostKey: host, Again: again,
	}))
	if err != nil {
		t.Fatalf("RequestRunnerInvitation failed: %v", err)
	}
	return reply.Msg
}

func (e *inviteEnv) approve(t *testing.T, id, name string) (string, error) {
	t.Helper()
	reply, err := e.service.ApproveRunnerInvitation(t.Context(), connect.NewRequest(&lgtmv1.ApproveRunnerInvitationRequest{
		Id: id, Name: name, RunsAgents: true, RunsTests: true, RunsPreviews: true,
	}))
	if err != nil {
		return "", err
	}
	return reply.Msg.GetToken(), nil
}

func (e *inviteEnv) cancel(t *testing.T, id string) error {
	t.Helper()
	_, err := e.service.CancelRunnerInvitation(t.Context(), connect.NewRequest(&lgtmv1.CancelRunnerInvitationRequest{Id: id}))
	return err
}

func (e *inviteEnv) list(t *testing.T) []*lgtmv1.RunnerInvitation {
	t.Helper()
	reply, err := e.service.ListRunnerInvitations(t.Context(), connect.NewRequest(&lgtmv1.ListRunnerInvitationsRequest{}))
	if err != nil {
		t.Fatalf("ListRunnerInvitations failed: %v", err)
	}
	return reply.Msg.GetInvitations()
}

// join uses a token on a computer with an identity.
func (e *inviteEnv) join(t *testing.T, text string, key, host []byte) (machines.Joined, error) {
	t.Helper()
	msg, err := machines.DecodeToken(text)
	if err != nil {
		t.Fatalf("the token text does not decode: %v", err)
	}
	return e.tokens.Redeem(t.Context(), machines.Redemption{
		TokenID: msg.GetTokenId(), Secret: msg.GetSecret(), PublicKey: key, HostName: "desk", HostKey: host,
	})
}

func TestApprovedInvitationJoinsAsAnApprovedMachine(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	first := e.request(t, keyOf(1), false).GetInvitation()
	if again := e.request(t, keyOf(1), true).GetInvitation(); again.GetId() != first.GetId() {
		t.Error("an open request was made twice")
	}
	early, err := e.approve(t, first.GetId(), "Desk")
	if err != nil {
		t.Fatal(err)
	}
	token, err := e.approve(t, first.GetId(), "Desk")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.join(t, early, keyOf(9), keyOf(1))
	requireRefusal(t, "the token of the earlier approval", err, machines.RefusalRevoked)
	joined, err := e.join(t, token, keyOf(9), keyOf(1))
	if err != nil {
		t.Fatal(err)
	}
	machine, err := e.reg.Get(t.Context(), e.obs, joined.MachineID)
	if err != nil || machine.Approval != machines.ApprovalApproved || machine.Name != "Desk" || !machine.RunsAgents || !machine.RunsTests || !machine.RunsPreviews {
		t.Errorf("the machine is %+v with %v, want an approved Desk with both roles", machine, err)
	}
	if got := e.request(t, keyOf(1), true); got.GetRunnerId() != joined.MachineID || got.GetInvitation() != nil {
		t.Errorf("a request of a joined computer answers %v, want its machine", got)
	}
	if err := e.cancel(t, first.GetId()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("canceling a joined request gives %v", err)
	}
	if n := len(e.list(t)); n != 0 {
		t.Errorf("%d requests are listed after the join, want none", n)
	}
}

func TestCanceledInvitationStaysCanceledUntilAskedAgain(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	id := e.request(t, keyOf(1), false).GetInvitation().GetId()
	token, err := e.approve(t, id, "Desk")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := e.cancel(t, id); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.join(t, token, keyOf(9), keyOf(1))
	requireRefusal(t, "a canceled request", err, machines.RefusalRevoked)
	if _, err := e.approve(t, id, "Desk"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("approving a canceled request gives %v", err)
	}
	// A restart of the desktop asks without `again`.
	kept := e.request(t, keyOf(1), false).GetInvitation()
	if kept.GetId() != id || kept.GetState() != lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED || kept.GetCanceledAt() == nil {
		t.Errorf("the request after a restart is %v, want the canceled one", kept)
	}
	if listed := e.list(t); len(listed) != 1 || listed[0].GetId() != id {
		t.Errorf("the list holds %v, want the canceled request", listed)
	}
	next := e.request(t, keyOf(1), true).GetInvitation()
	if next.GetId() == id || next.GetState() != lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_OPEN {
		t.Errorf("asking again gives %v, want a new open request", next)
	}
	if listed := e.list(t); len(listed) != 1 || listed[0].GetId() != next.GetId() {
		t.Errorf("the list holds %v, want the new request alone", listed)
	}
}

func TestRemovedMachineIsNotRequestedAgainByItself(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	token, err := e.approve(t, e.request(t, keyOf(1), false).GetInvitation().GetId(), "Desk")
	if err != nil {
		t.Fatal(err)
	}
	joined, err := e.join(t, token, keyOf(9), keyOf(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.RemoveRunner(t.Context(), connect.NewRequest(&lgtmv1.RemoveRunnerRequest{Id: joined.MachineID})); err != nil {
		t.Fatal(err)
	}
	if got := e.request(t, keyOf(1), false).GetInvitation(); got.GetState() != lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED {
		t.Errorf("the request after the removal is %v, want a canceled one", got)
	}
}

func TestInvitationRefusesATakenNameAndKeepsTheToken(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	token, err := e.approve(t, e.request(t, keyOf(1), false).GetInvitation().GetId(), "Desk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.join(t, token, keyOf(9), keyOf(1)); err != nil {
		t.Fatal(err)
	}
	before := e.tokenCount(t)
	if _, err := e.approve(t, e.request(t, keyOf(2), false).GetInvitation().GetId(), "desk"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("a taken name gives %v", err)
	}
	if after := e.tokenCount(t); after != before {
		t.Errorf("the refused approval left %d tokens, want %d", after, before)
	}
}

// The server's own runner and another runner never share a computer, whichever joins first.
func TestServerComputerJoinsOnce(t *testing.T) {
	t.Parallel()
	for name, own := range map[string][2]bool{"own runner first": {true, false}, "own runner second": {false, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newInviteEnv(t)
			first, _ := e.create(t, machines.TokenOptions{HostsServer: own[0]})
			second, _ := e.create(t, machines.TokenOptions{HostsServer: own[1]})
			if _, err := e.join(t, first.Text, keyOf(8), keyOf(1)); err != nil {
				t.Fatal(err)
			}
			_, err := e.join(t, second.Text, keyOf(9), keyOf(1))
			requireRefusal(t, "a second runner on the server's computer", err, machines.RefusalHostJoined)
			if _, err := e.join(t, second.Text, keyOf(9), keyOf(2)); err != nil {
				t.Errorf("another computer cannot use the same token: %v", err)
			}
		})
	}
	t.Run("two ordinary runners", func(t *testing.T) {
		t.Parallel()
		e := newInviteEnv(t)
		for i := range byte(2) {
			token, _ := e.create(t, machines.TokenOptions{})
			if _, err := e.join(t, token.Text, keyOf(8+i), keyOf(1)); err != nil {
				t.Errorf("runner %d on one computer: %v", i, err)
			}
		}
	})
}

func TestSimultaneousJoinsOfTheServerComputerAdmitOne(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	for round := range byte(10) {
		host := keyOf(100 + round)
		var wait sync.WaitGroup
		results := make([]error, 2)
		for i := range results {
			token, _ := e.create(t, machines.TokenOptions{HostsServer: i == 0})
			wait.Go(func() { _, results[i] = e.join(t, token.Text, keyOf(2*round+byte(i)+1), host) })
		}
		wait.Wait()
		joined := 0
		for _, err := range results {
			if err == nil {
				joined++
			} else {
				requireRefusal(t, "the later join", err, machines.RefusalHostJoined)
			}
		}
		if joined != 1 {
			t.Fatalf("round %d admitted %d runners, want 1", round, joined)
		}
	}
}

func TestSimultaneousRequestsOfOneComputerMakeOne(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	ids := make([]string, 8)
	var wait sync.WaitGroup
	for i := range ids {
		wait.Go(func() { ids[i] = e.request(t, keyOf(1), true).GetInvitation().GetId() })
	}
	wait.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("the requests are %v, want one", ids)
		}
	}
}

// A join with an ordinary token answers the request of its computer, before and after the approval.
func TestManualJoinEndsTheRequest(t *testing.T) {
	t.Parallel()
	for name, approved := range map[string]bool{"before the approval": false, "after the approval": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newInviteEnv(t)
			id := e.request(t, keyOf(1), false).GetInvitation().GetId()
			var invited string
			if approved {
				var err error
				if invited, err = e.approve(t, id, "Desk"); err != nil {
					t.Fatal(err)
				}
			}
			manual, _ := e.create(t, machines.TokenOptions{})
			joined, err := e.join(t, manual.Text, keyOf(8), keyOf(1))
			if err != nil {
				t.Fatal(err)
			}
			if got := e.request(t, keyOf(1), true); got.GetRunnerId() != joined.MachineID || len(e.list(t)) != 0 {
				t.Errorf("after the join the request is %v and the list %v, want the machine and no request", got, e.list(t))
			}
			if _, err := e.approve(t, id, "Desk"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Errorf("approving the request of a machine gives %v", err)
			}
			if approved {
				_, err := e.join(t, invited, keyOf(9), keyOf(1))
				requireRefusal(t, "the token of the ended request", err, machines.RefusalRevoked)
			}
			// The owner may still add a second runner on purpose.
			second, _ := e.create(t, machines.TokenOptions{})
			if _, err := e.join(t, second.Text, keyOf(9), keyOf(1)); err != nil {
				t.Errorf("a second ordinary runner: %v", err)
			}
		})
	}
}

// The end of the machine that answered a request keeps the desktop from asking again by itself.
func TestRevokedManualJoinLeavesTheRequestCanceled(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	e.request(t, keyOf(1), false)
	manual, _ := e.create(t, machines.TokenOptions{})
	if _, err := e.join(t, manual.Text, keyOf(8), keyOf(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.RevokeRunnerToken(t.Context(), connect.NewRequest(&lgtmv1.RevokeRunnerTokenRequest{TokenId: manual.ID})); err != nil {
		t.Fatal(err)
	}
	got := e.request(t, keyOf(1), false).GetInvitation()
	if got.GetState() != lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED || len(e.list(t)) != 1 {
		t.Errorf("the request is %v with the list %v, want one canceled request", got, e.list(t))
	}
}

func TestInvitationWorksOnlyOnItsComputer(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	id := e.request(t, keyOf(1), false).GetInvitation().GetId()
	token, err := e.approve(t, id, "Desk")
	if err != nil {
		t.Fatal(err)
	}
	for name, host := range map[string][]byte{"another computer": keyOf(2), "a computer without an identity": nil} {
		_, err := e.join(t, token, keyOf(9), host)
		requireRefusal(t, name, err, machines.RefusalWrongComputer)
	}
	if listed := e.list(t); len(listed) != 1 || listed[0].GetId() != id {
		t.Errorf("after the refusals the list is %v, want the open request", listed)
	}
	if _, err := e.join(t, token, keyOf(9), keyOf(1)); err != nil {
		t.Errorf("the computer of the request cannot join: %v", err)
	}
}

// An approval, its join, a manual join and a cancel of one computer never deadlock, and the token of
// the request never adds a second machine.
func TestSimultaneousDecisionsOnOneComputer(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	for round := range byte(20) {
		host := keyOf(100 + round)
		id := e.request(t, host, false).GetInvitation().GetId()
		name := string(rune('a' + round))
		invited, err := e.approve(t, id, name)
		if err != nil {
			t.Fatal(err)
		}
		manual, _ := e.create(t, machines.TokenOptions{})
		var wait sync.WaitGroup
		var invitedErr, manualErr, approveErr, cancelErr error
		wait.Go(func() { _, invitedErr = e.join(t, invited, keyOf(2*round+1), host) })
		wait.Go(func() { _, manualErr = e.join(t, manual.Text, keyOf(2*round+2), host) })
		wait.Go(func() { _, approveErr = e.approve(t, id, name) })
		wait.Go(func() { cancelErr = e.cancel(t, id) })
		wait.Wait()
		if manualErr != nil {
			t.Fatalf("round %d: the ordinary join failed: %v", round, manualErr)
		}
		if invitedErr != nil {
			if _, refused := machines.RefusalOf(invitedErr); !refused {
				t.Fatalf("round %d: the invited join failed: %v", round, invitedErr)
			}
		}
		for _, err := range []error{approveErr, cancelErr} {
			if err != nil && connect.CodeOf(err) != connect.CodeFailedPrecondition && connect.CodeOf(err) != connect.CodeAlreadyExists {
				t.Fatalf("round %d: a decision failed: %v", round, err)
			}
		}
		if n := len(e.list(t)); n != 0 {
			t.Fatalf("round %d: %d requests are listed beside the machine, want none", round, n)
		}
	}
}

// Two identifiers of one millisecond sort in any order, so the current request never depends on them.
func TestNewRequestReplacesTheCanceledOne(t *testing.T) {
	t.Parallel()
	e := newInviteEnv(t)
	first := e.request(t, keyOf(1), false).GetInvitation().GetId()
	if err := e.cancel(t, first); err != nil {
		t.Fatal(err)
	}
	open := e.request(t, keyOf(1), true).GetInvitation().GetId()
	higher := open[:14] + "7fff-bfff-ffffffffffff"
	if _, err := e.obs.Exec(t.Context(), `UPDATE runner_invitations SET id = $1 WHERE id = $2`, higher, first); err != nil {
		t.Fatal(err)
	}
	// A late decision on the replaced request leaves the current one open.
	if _, err := e.approve(t, higher, "Desk"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("approving the replaced request gives %v", err)
	}
	if err := e.cancel(t, higher); err != nil {
		t.Errorf("canceling the replaced request gives %v", err)
	}
	e.requireCurrent(t, keyOf(1), open)
}

func TestNewRequestReplacesTheCanceledOneInSQLite(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "machines.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), machines.Migrations()); err != nil {
		t.Fatal(err)
	}
	e := &inviteEnv{service: machines.NewService(db, nil, nil, nil)}
	id := e.request(t, keyOf(1), false).GetInvitation().GetId()
	// Enough rounds for identifiers of one millisecond in both orders.
	for range 60 {
		if err := e.cancel(t, id); err != nil {
			t.Fatal(err)
		}
		id = e.request(t, keyOf(1), true).GetInvitation().GetId()
		e.requireCurrent(t, keyOf(1), id)
	}
}

// requireCurrent checks that both ways to read the requests of a computer give one open request.
func (e *inviteEnv) requireCurrent(t *testing.T, host []byte, id string) {
	t.Helper()
	for _, again := range []bool{false, true} {
		if got := e.request(t, host, again).GetInvitation(); got.GetId() != id || got.GetState() != lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_OPEN {
			t.Fatalf("a request with again=%t answers %v, want the open request %s", again, got, id)
		}
	}
	if listed := e.list(t); len(listed) != 1 || listed[0].GetId() != id {
		t.Fatalf("the list holds %v, want the open request %s alone", listed, id)
	}
}
