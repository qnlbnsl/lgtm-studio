package linktest

import (
	"bytes"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestLocalProfileAcrossRestarts exercises desktop storage with no PostgreSQL
// database or vault server. The second client joins after the server restarts.
// It has never received the account, so a successful turn requires the server
// to recover both its identity and the saved account from local storage.
func TestLocalProfileAcrossRestarts(t *testing.T) {
	t.Parallel()
	f := startSignInFixture(t, true)
	identity := bytes.Clone(f.server.SigningPublicKey)
	first := f.addMachine(t, "Laptop", false)
	first.waitChoice(t, false)
	f.setAccepted(t, signInTokenA)
	first.writeDescription(t)
	account := f.addSignIn(t, "Personal", signInTokenA)
	f.waitState(t, account, first.id, works)
	first.waitChoiceWithSignIn(t, true, account)
	run := func(machine *signInMachine) string {
		t.Helper()
		lead := machine.createLead(t, machine.addRepository(t), "Check the saved account", &account)
		startID, command := machine.latestStart(t, lead, 0)
		seen := machine.seen(t, startID)
		if command.GetSignInId() != account || !seen.Accepted || seen.TokenSHA256 != signInDigest(signInTokenA) {
			t.Fatal("The agent did not run with the saved account.")
		}
		f.idle(t, lead, "the lead to complete its first turn")
		return lead
	}
	lead := run(first)
	f.stop(t, lead)
	before := f.thread(t, lead)
	if len(before) == 0 {
		t.Fatal("The first agent did not produce a thread.")
	}

	f.server.Restart(t)
	if !bytes.Equal(identity, f.server.SigningPublicKey) {
		t.Fatal("The server lost its signing identity.")
	}
	waitForClient(t, f.page, first.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	if len(f.thread(t, lead)) < len(before) {
		t.Fatal("The server lost part of the first conversation.")
	}
	second := f.addMachine(t, "Second client", false)
	f.waitState(t, account, second.id, works)
	second.waitChoiceWithSignIn(t, true, account)
	run(second)
}
