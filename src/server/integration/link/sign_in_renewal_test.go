package linktest

import (
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// renewal is what the server stores of an agent whose sign-in has a new secret.
type renewal struct {
	State, Mark string
	// Starts counts the start commands of the machine, and Checks its open checks of the sign-in.
	Starts, Checks int
}

func (f *signInFixture) renewal(t *testing.T, m *signInMachine, agentID string) renewal {
	t.Helper()
	var r renewal
	if err := f.db.QueryRow(t.Context(), `
SELECT state, coalesce(sign_in_renewal, ''),
       (SELECT count(*) FROM link_commands WHERE machine_id = $2 AND action = 'start_agent'),
       (SELECT count(*) FROM link_commands c JOIN sign_ins s ON s.id = a.sign_in_id
        WHERE c.machine_id = $2 AND c.action = 'describe_harness' AND c.outcome IS NULL
          AND c.created_at >= s.secret_changed_at)
FROM agents a WHERE id = $1`, agentID, m.id).Scan(&r.State, &r.Mark, &r.Starts, &r.Checks); err != nil {
		t.Fatalf("Could not read the agent's renewal: %v.", err)
	}
	return r
}

// waitUnchecked waits until the agent's old start ended while the check of the new token is held.
// No new start may exist then, whatever an earlier check of the sign-in said.
func (f *signInFixture) waitUnchecked(t *testing.T, m *signInMachine, agentID string, starts int) {
	t.Helper()
	var r renewal
	waitFor(t, signInWait, "the agent's old start to end", func() bool {
		r = f.renewal(t, m, agentID)
		return r.State == "stopped" || r.Starts > starts
	})
	if r.Starts != starts || r.Mark != "stopping" || r.Checks == 0 {
		t.Fatalf("The agent must wait for a check of its new token, got %+v with %d starts before.", r, starts)
	}
}

// waitRenewed waits until the agent is idle again after exactly one new start with the token.
func (f *signInFixture) waitRenewed(t *testing.T, m *signInMachine, agentID, token string, starts int) {
	t.Helper()
	waitFor(t, signInWait, "the one new start of the agent", func() bool {
		r := f.renewal(t, m, agentID)
		if r.State == "stopped" && r.Mark == "" {
			t.Fatalf("The agent stayed stopped without a reason to wait: %+v.", r)
		}
		return r.State == "idle" && r.Mark == "" && r.Starts > starts
	})
	if r := f.renewal(t, m, agentID); r.Starts != starts+1 {
		t.Fatalf("The agent started %d times after the replacement, want once.", r.Starts-starts)
	}
	id, _ := m.latestStart(t, agentID, starts)
	if seen := m.seen(t, id); seen.TokenSHA256 != signInDigest(token) || !seen.Accepted {
		t.Fatal("The new start did not receive the newest token.")
	}
}

// A renewed agent starts only when its machine has checked the new token with success (issue 2577).
// Neither an earlier success nor an earlier refusal of the sign-in counts, a restart of the server
// keeps the wait, and a refused new token or a check without an answer leaves the agent stopped with
// a note that says so and names the sign-in.
func TestSignInRenewalWaitsForItsOwnCheck(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name                     string
		refusedBefore, restarted bool
		refused, unanswered      bool
	}{
		{name: "after an accepted token"},
		{name: "after a refused token", refusedBefore: true},
		{name: "across a restart of the server", refusedBefore: true, restarted: true},
		{name: "a new token that is refused", refused: true},
		{name: "a check that nobody answers", unanswered: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newSignInFixture(t)
			desk := f.addMachine(t, "Desk", false)
			f.setAccepted(t, signInTokenA)
			account := f.addSignIn(t, "Personal", signInTokenA)
			desk.rescan(t)
			desk.waitChoiceWithSignIn(t, true, account)
			lead := desk.createLead(t, desk.addRepository(t), "renewal goal", nil)
			f.idle(t, lead, "the lead's first turn")
			starts := desk.startCount()

			f.setAccepted(t, signInTokenB)
			desk.writeDescription(t)
			if test.refusedBefore {
				f.check(t, account)
				f.waitState(t, account, desk.id, refused)
				desk.rescan(t)
				desk.waitChoice(t, false)
			}
			release := desk.holdSignInChecks(t)
			f.replace(t, account, signInTokenB)
			f.waitUnchecked(t, desk, lead, starts)
			if test.restarted {
				f.server.Restart(t)
				f.waitUnchecked(t, desk, lead, starts)
			}
			want := webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT
			switch {
			case test.unanswered:
				// The check ends without an answer while the relay still holds it.
				if _, err := f.db.Exec(t.Context(), "UPDATE link_commands SET expires_at = now() - interval '1 hour' WHERE action = 'describe_harness' AND outcome IS NULL"); err != nil {
					t.Fatal(err)
				}
				want = webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_NOT_CHECKED
			case test.refused:
				f.setAccepted(t, signInTokenA)
				desk.writeDescription(t)
				release()
			default:
				release()
				f.waitRenewed(t, desk, lead, signInTokenB, starts)
				return
			}
			waitFor(t, signInWait, "the end of the wait", func() bool { return f.renewal(t, desk, lead).Mark == "" })
			if r := f.renewal(t, desk, lead); r.State != "stopped" || r.Starts != starts {
				t.Fatalf("The agent did not stay stopped without a successful check: %+v.", r)
			}
			note := f.waitNote(t, lead, "the reason of the stop", want)
			if note.GetSubject() != "Personal" {
				t.Fatalf("The note names %q, want the sign-in.", note.GetSubject())
			}
		})
	}
}

// A second new token moves the wait to that token, while the agent's old start ends and also after
// it ended, and also for an account that is not the preferred one of the machine (issue 2577). The
// agent then starts once.
func TestSignInRenewalFollowsTheNewestToken(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name             string
		other, whileIdle bool
	}{
		{name: "the preferred account", whileIdle: true},
		{name: "the preferred account of a stopped agent"},
		{name: "another account", other: true, whileIdle: true},
		{name: "another account of a stopped agent", other: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newSignInFixture(t)
			desk := f.addMachine(t, "Desk", false)
			f.setAccepted(t, signInTokenA, signInOwnerToken)
			preferred := f.addSignIn(t, "Preferred", signInTokenA)
			account, chosen := preferred, (*string)(nil)
			desk.rescan(t)
			desk.waitChoiceWithSignIn(t, true, preferred)
			if test.other {
				account = f.addSignIn(t, "Other", signInOwnerToken)
				chosen = &account
				f.check(t, account)
				f.waitState(t, account, desk.id, works)
			}
			lead := desk.createLead(t, desk.addRepository(t), "newest token goal", chosen)
			f.idle(t, lead, "the lead's first turn")
			starts := desk.startCount()

			release := desk.holdSignInChecks(t)
			f.replace(t, account, signInTokenB)
			if !test.whileIdle {
				f.waitUnchecked(t, desk, lead, starts)
			}
			f.setAccepted(t, signInTokenA, signInOwnerToken)
			desk.writeDescription(t)
			f.replace(t, account, signInOwnerToken)
			f.waitUnchecked(t, desk, lead, starts)
			release()
			f.waitRenewed(t, desk, lead, signInOwnerToken, starts)
			// The checks that settle later must not start the agent again.
			waitFor(t, signInWait, "the last check", func() bool { return f.renewal(t, desk, lead).Checks == 0 })
			time.Sleep(200 * time.Millisecond)
			if r := f.renewal(t, desk, lead); r.State != "idle" || r.Starts != starts+1 {
				t.Fatalf("A late check changed the renewed agent: %+v.", r)
			}
		})
	}
}

// A third token replaces the second one while the agent's new start is on its way to the machine. The
// runner cannot start the agent with the older token, and the agent starts once more with the newest
// one instead of ending as failed (issue 2577).
func TestSignInRenewalOvertakenByAnotherToken(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	desk := f.addMachine(t, "Desk", false)
	f.setAccepted(t, signInTokenA, signInTokenB, signInOwnerToken)
	account := f.addSignIn(t, "Personal", signInTokenA)
	desk.rescan(t)
	desk.waitChoiceWithSignIn(t, true, account)
	lead := desk.createLead(t, desk.addRepository(t), "overtaken renewal goal", nil)
	f.idle(t, lead, "the lead's first turn")
	starts := desk.startCount()

	held, release := desk.holdAgentStarts(t)
	f.replace(t, account, signInTokenB)
	receive(t, held, "the start with the second token")
	f.replace(t, account, signInOwnerToken)
	if r := f.renewal(t, desk, lead); r.State != "starting" || r.Mark != "waiting" {
		t.Fatalf("The new start does not wait for the third token: %+v.", r)
	}
	release()
	waitFor(t, signInWait, "the start with the third token", func() bool {
		r := f.renewal(t, desk, lead)
		if r.State == "failed" {
			t.Fatalf("The overtaken start ended the agent: %v.", f.log.latest(lead).GetFailure())
		}
		return r.State == "idle" && r.Mark == "" && r.Starts > starts+1
	})
	if r := f.renewal(t, desk, lead); r.Starts != starts+2 {
		t.Fatalf("The agent started %d times, want twice.", r.Starts-starts)
	}
	id, _ := desk.latestStart(t, lead, starts+1)
	if seen := desk.seen(t, id); seen.TokenSHA256 != signInDigest(signInOwnerToken) || !seen.Accepted {
		t.Fatal("The last start did not receive the newest token.")
	}
	if scalar[bool](t, f.db, "SELECT EXISTS(SELECT FROM thread_items WHERE agent_id=$1 AND note_kind=$2)", lead, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)) {
		t.Fatal("The thread says that the agent failed.")
	}
}
