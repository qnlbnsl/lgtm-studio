package linktest

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStageTwoExtrasContext runs the paired check E3 of the extras of a conversation
// (docs/specs/2026-12-02-conversation-extras-design.md, "Paired checks"): context usage shows. It
// starts a server, a client and the stand-in, restarts the client once, and waits for no limit of
// the product: the eleven readings arrive within one turn, so the 10 seconds between two reports
// never pass. The share and its warning colour on the page belong to the website's item; this
// check reads the agent's stored reading, from which the page computes them.
func TestStageTwoExtrasContext(t *testing.T) {
	t.Parallel()
	const goal = "stage two extras context goal"
	const second, eleven, restarted, fresh = "stage two second reading", "stage two eleven readings", "stage two after the restart", "stage two new session"
	f := newStageTwoExtrasFixture(t)
	readings := make([]sprintSevenAction, 0, 12)
	for n := range 11 {
		readings = append(readings, stageTwoUsage(stageTwoElevenUsed(n), 200000))
	}
	readings = append(readings, sevenText("eleven readings are sent"))
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id, start)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{
				{stageTwoUsage(50000, 200000), sevenText("the goal is read")},
				{stageTwoUsage(170000, 200000), sevenText("the second message is read")},
				readings,
			}
		case 1:
			// The saved session is missing, so the next resume opens a new one.
			config.Sessions = nil
		case 2:
			config.SessionID = "stage-two-extras-fresh"
			config.Sessions = []string{config.SessionID}
			config.Turns = [][]sprintSevenAction{{sevenMark("fresh"), sevenWait("fresh-go"), stageTwoUsage(20000, 200000), sevenText("the new session is read")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)

	// 50,000 of 200,000 tokens, then 170,000. Each turn's reading is stored before its end.
	if idle := f.log.wait(t, sprintSixWait, "the first reading", lead, stageTwoIdle); !stageTwoReading(50000, 200000)(idle) {
		t.Fatalf("The idle lead holds the reading %v, want 50,000 of 200,000 tokens.", idle.GetContext())
	}
	reply, err := f.message(t, lead, second)
	if err != nil {
		t.Fatalf("The second message was refused (%s).", connect.CodeOf(err))
	}
	if ended := stageTwoTurnEnd(t, f, lead, reply.GetTurn()); !stageTwoReading(170000, 200000)(ended) {
		t.Fatalf("The lead's turn ended with the reading %v, want 170,000 of 200,000 tokens.", ended.GetContext())
	}

	// Eleven readings within one turn reach the server as at most two reports, and the last is
	// stored before the turn's end.
	reply, err = f.message(t, lead, eleven)
	if err != nil {
		t.Fatalf("The message of the eleven readings was refused (%s).", connect.CodeOf(err))
	}
	ended := stageTwoTurnEnd(t, f, lead, reply.GetTurn())
	last := stageTwoElevenUsed(10)
	if !stageTwoReading(last, 200000)(ended) {
		t.Fatalf("The lead's turn ended with the reading %v, want the last of the eleven.", ended.GetContext())
	}
	var seen []uint64
	for _, record := range f.log.of(lead) {
		used := record.GetContext().GetUsedTokens()
		if used >= stageTwoElevenUsed(0) && used <= last && !slices.Contains(seen, used) {
			seen = append(seen, used)
		}
	}
	if len(seen) > 2 {
		t.Fatalf("The server stored %d of the eleven readings, want at most two reports.", len(seen))
	}

	// A restart of the client keeps the stored reading, and a turn without a reading keeps it too.
	f.run.stop(t)
	f.run = startClient(t, f.opts)
	f.leg = f.nextWelcomed(t, "the restarted client's stream")
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	reply, err = f.message(t, lead, restarted)
	if err != nil {
		t.Fatalf("The message after the client's restart was refused (%s).", connect.CodeOf(err))
	}
	if ended := stageTwoTurnEnd(t, f, lead, reply.GetTurn()); !stageTwoReading(last, 200000)(ended) {
		t.Fatalf("After the client's restart the lead holds the reading %v, want the stored one.", ended.GetContext())
	}
	if journal := f.journal(t, leadStart); stageTwoPrompt(t, journal, restarted) < 0 {
		t.Fatal("The message after the restart did not reach the kept session.")
	}

	// A resume that opens a new session shows no reading until the session's first one.
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop", lead, lifecycleStopped)
	if _, err := f.resume(t, lead, nil); err != nil {
		t.Fatalf("The resume of the stopped lead was refused (%s).", connect.CodeOf(err))
	}
	f.log.wait(t, sprintSixWait, "the resume to find no saved session", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED && sprintSixResumable(true)(agent)
	})
	text := fresh
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The resume into a new session was refused (%s).", connect.CodeOf(err))
	}
	newStart := f.start(t, 2)
	f.waitMarker(t, newStart, "fresh")
	f.log.wait(t, sprintSixWait, "the new session to clear the reading", lead, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) && agent.GetContext() == nil
	})
	f.release(t, newStart, "fresh-go")
	f.log.wait(t, sprintSixWait, "the new session's first reading", lead, stageTwoReading(20000, 200000))
}

// stageTwoElevenUsed is the nth of the eleven readings, from 0.
func stageTwoElevenUsed(n int) uint64 {
	return 100000 + uint64(n+1)*1000
}

// stageTwoTurnEnd waits for the first record of the agent that is idle after a record of the turn,
// and returns it.
func stageTwoTurnEnd(t *testing.T, f *stageTwoExtrasFixture, agentID string, turn uint64) *webv1.Agent {
	t.Helper()
	var ended *webv1.Agent
	waitFor(t, sprintSixWait, "the end of the turn", func() bool {
		records := f.log.of(agentID)
		began := slices.IndexFunc(records, func(agent *webv1.Agent) bool { return agent.GetActiveTurn() == turn })
		if began < 0 {
			return false
		}
		if at := slices.IndexFunc(records[began:], stageTwoIdle); at >= 0 {
			ended = records[began+at]
		}
		return ended != nil
	})
	return ended
}
