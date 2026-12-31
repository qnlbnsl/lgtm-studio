package architecture

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// sharing starts an analysis whose map needs count descriptions, with the real limit for the split,
// and returns its job once the boundaries are accepted.
func (f *fixture) sharing(count int) (string, []string) {
	f.t.Helper()
	return f.sharingAbove(0, count)
}

// batches starts an analysis whose queue holds count batches, however small the map is.
func (f *fixture) batches(count int) string {
	f.t.Helper()
	job, _ := f.sharingAbove(1, count*batchSize)
	return job
}

func (f *fixture) sharingAbove(limit, count int) (string, []string) {
	f.t.Helper()
	f.stop()
	f.limits.SplitAbove = limit
	f.restart()
	scan, paths := largeScan(count)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", goodPlan()); !result.GetAccepted() {
		f.t.Fatalf("The plan was refused: %v", result)
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	return started.GetId(), paths
}

func (f *fixture) shares(jobID string) []shareRow {
	f.t.Helper()
	var out []shareRow
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		out, err = listShares(ctx, tx, jobID)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// inState counts the shares of a job in a state.
func (f *fixture) inState(jobID, state string) int {
	n := 0
	for _, share := range f.shares(jobID) {
		if share.state == state {
			n++
		}
	}
	return n
}

func (f *fixture) describers() []sent {
	f.chats.mu.Lock()
	defer f.chats.mu.Unlock()
	return slices.Clone(f.chats.describers)
}

// describeShare describes the batch of an agent and returns the answer, which holds the next batch.
func (f *fixture) describeShare(share shareRow) string {
	f.t.Helper()
	result := f.describe(share.agentID, batch(trimmed(share.items))...).GetArchitecture()
	if !result.GetAccepted() {
		f.t.Fatalf("A batch of the queue was refused: %s", result.GetText())
	}
	return result.GetText()
}

// held returns the batch that an agent describes now.
func (f *fixture) held(jobID, agentID string) (shareRow, bool) {
	f.t.Helper()
	for _, share := range f.shares(jobID) {
		if share.agentID == agentID && share.state == shareWorking {
			return share, true
		}
	}
	return shareRow{}, false
}

// workThrough describes as an agent does: batch after batch, until the answer ends its work, and
// then the end of its turn. It returns how many batches the agent described.
func (f *fixture) workThrough(jobID, agentID string) int {
	f.t.Helper()
	for n := 1; ; n++ {
		share, ok := f.held(jobID, agentID)
		if !ok {
			f.t.Fatalf("The agent %s holds no batch.", agentID)
		}
		if strings.Contains(f.describeShare(share), toolShareDone) {
			f.turnEnds(agentID, f.machine)
			return n
		}
	}
}

// drain lets every agent work through the queue until no batch waits and none is described.
func (f *fixture) drain(jobID string) {
	f.t.Helper()
	f.until("the queue is empty", func() bool {
		for _, share := range f.shares(jobID) {
			if share.state == shareWorking {
				if _, missing := f.missing(jobID, share.items); missing > 0 {
					f.workThrough(jobID, share.agentID)
				}
			}
		}
		return f.inState(jobID, shareWaiting)+f.inState(jobID, shareWorking) == 0
	})
}

func (f *fixture) missing(jobID string, items []string) (done, missing int) {
	f.t.Helper()
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		row, err := readGraph(ctx, tx, f.job(jobID).graphID)
		if err != nil {
			return err
		}
		entry, err := f.svc.graphFor(ctx, tx, row)
		if err != nil {
			return err
		}
		_, missing = entry.reader.PendingDescriptions(0, items)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	return len(items) - missing, missing
}

func trimmed(items []string) []string {
	var out []string
	for _, item := range items {
		out = append(out, strings.TrimPrefix(item, "f:"))
	}
	return out
}

func TestSeveralAgentsDescribeALargeMap(t *testing.T) {
	t.Parallel()
	onBothStores(t, severalAgentsDescribeALargeMap)
}

// severalAgentsDescribeALargeMap follows a queue of thirty batches: at most four agents run, each with
// the choice of the job, each describes its own batch only and gets the next one with the answer, the
// dedicated agent describes none of them, and the map is complete when the queue is empty.
func severalAgentsDescribeALargeMap(t *testing.T, f *fixture) {
	job, _ := f.sharing(300)
	f.until("four agents work", func() bool { return f.inState(job, shareWorking) == shareAgents })
	shares := f.shares(job)
	if len(shares) != 30 || shares[4].state != shareWaiting || len(shares[0].items) != batchSize {
		t.Fatalf("300 items were not split into thirty batches with four agents: %+v", shares)
	}
	start, choice := f.describers()[0], f.chats.lastStart().choice
	if start.choice != choice || !strings.Contains(start.text, "It has 10 items") || start.repositoryID != f.repo {
		t.Fatalf("A describing agent started with %+v, want the choice %+v of the dedicated agent", start, choice)
	}
	if activity := f.job(job).activity; activity != fmt.Sprintf(activitySharing, 0, 300) {
		t.Fatalf("The job says %q", activity)
	}

	// An agent describes only its own share, and marks no package and writes no plan and no note.
	first, second := shares[0], shares[1]
	foreign := f.describe(first.agentID, batch(trimmed(second.items[:1]))...).GetArchitecture()
	if foreign.GetAccepted() || !strings.Contains(foreign.GetText(), toolNotYourShare) {
		t.Fatalf("An agent described an item of another batch: %v", foreign)
	}
	if result := f.submit(first.agentID, goodPlan()); result.GetAccepted() || result.GetText() != toolShareOnly {
		t.Fatalf("A describing agent sent a plan: %v", result)
	}
	if result := f.notes(first.agentID, &linkv1.ArchitectureChangeNote{Item: "server/part000.go", Note: "Now keeps a record."}); result.GetAccepted() {
		t.Fatalf("A describing agent wrote a note: %v", result)
	}
	if text := f.lookup(first.agentID).GetArchitecture().GetText(); text == "" {
		t.Fatal("A describing agent cannot look at the map.")
	}
	listed := f.describe(first.agentID).GetArchitecture().GetText()
	if !strings.Contains(listed, strings.TrimPrefix(first.items[0], "f:")) || strings.Contains(listed, strings.TrimPrefix(second.items[0], "f:")) ||
		!strings.Contains(listed, "0 of 10") {
		t.Fatalf("The list is not that of the batch: %s", listed)
	}
	// Another machine cannot use the agent's tools.
	if refusal := f.tool(first.agentID, f.otherMachine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Describe{
		Describe: &linkv1.ArchitectureDescriptionBatch{}}}).GetRefusal(); refusal.GetSentence() != toolNotYours {
		t.Fatalf("Another machine used the tools: %v", refusal)
	}
	// The dedicated agent leaves the items to them, and the end of its turn ends nothing.
	if result := f.describe("agent-1", batch(trimmed(first.items[:1]))...).GetArchitecture(); result.GetAccepted() || !strings.Contains(result.GetText(), toolSharesRunning) {
		t.Fatalf("The dedicated agent described an item of a share: %v", result)
	}
	f.turnEnds("agent-1", f.machine)

	// The first batch is done, and its agent goes on with the next waiting one in the same turn.
	answer := f.describeShare(first)
	next, ok := f.held(job, first.agentID)
	if !ok || next.number != 5 || next.attempts != 1 || !strings.Contains(answer, trimmed(next.items)[0]) || f.shares(job)[0].state != shareDone {
		t.Fatalf("The agent did not get the next batch: %+v %s", next, answer)
	}
	if n := len(f.describers()); n != shareAgents || len(f.chats.interrupted()) != 0 {
		t.Fatalf("%d agents started and %d were stopped, want the first four to go on", n, len(f.chats.interrupted()))
	}
	// It describes sixty items in all, and a fresh agent takes its place.
	if n := f.workThrough(job, first.agentID); n != agentItems/batchSize-1 {
		t.Fatalf("The agent described %d further batches", n)
	}
	f.until("a fresh agent starts", func() bool { return len(f.describers()) == 5 })
	if !slices.Contains(f.chats.interrupted(), first.chatID) {
		t.Fatal("The agent that described its sixty items still runs.")
	}
	f.usage(first.agentID, 1, 10, 10, "1000000")
	f.drain(job)
	ended := f.ended(job)
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || ended.descriptionsDone != 300 {
		t.Fatalf("The described map is not complete: %v %q %d", ended.analysis, ended.incompleteSentence, ended.descriptionsDone)
	}
	if n := len(f.describers()); n > 8 {
		t.Fatalf("%d agents started for 300 items", n)
	}
	if ended.tokens != 10 {
		t.Fatalf("The job counts %d tokens, want each agent once", ended.tokens)
	}
	if starts, sends := f.chats.counts(); starts != 1 || sends != 0 {
		t.Fatalf("The dedicated agent was started %d times and got %d messages, want 1 and 0", starts, sends)
	}
}

func TestAShareOfAFailedAgentIsGivenAgain(t *testing.T) {
	t.Parallel()
	onBothStores(t, aShareOfAFailedAgentIsGivenAgain)
}

// aShareOfAFailedAgentIsGivenAgain lets one agent fail three times and the others finish. The map
// then ends partial and says which part is missing, and the usage of every agent is counted.
func aShareOfAFailedAgentIsGivenAgain(t *testing.T, f *fixture) {
	job := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(job, shareWorking) == 2 })
	shares := f.shares(job)
	f.usage(shares[1].agentID, 1, 100, 100, "2000000")
	f.workThrough(job, shares[1].agentID)
	for attempt := 1; attempt <= shareAttempts; attempt++ {
		var share shareRow
		f.until("an agent tries the first share", func() bool {
			share = f.shares(job)[0]
			return share.state == shareWorking && share.attempts == attempt
		})
		f.usage(share.agentID, 1, 10, 10, "1000000")
		if attempt == 2 {
			// It stops without a turn that ends, as when its process is gone.
			f.chats.mu.Lock()
			f.chats.ended = map[string]bool{share.chatID: true}
			f.chats.mu.Unlock()
			continue
		}
		f.turnEndsWith(share.agentID, linkv1.TurnOutcome_TURN_OUTCOME_FAILED)
	}
	ended := f.ended(job)
	want := fmt.Sprintf(incompleteShares, 1, 2)
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || ended.descriptionsDone != 10 ||
		!strings.Contains(ended.incompleteSentence, want) || !strings.Contains(ended.incompleteSentence, "The agent's turn errored.") {
		t.Fatalf("The map does not say what is missing: %v %d %q", ended.analysis, ended.descriptionsDone, ended.incompleteSentence)
	}
	if n := len(f.describers()); n != 4 {
		t.Fatalf("%d agents started, want one for the finished batch and three for the other", n)
	}
	if ended.tokens != 130 {
		t.Fatalf("The job counts %d tokens, want the 130 of all describing agents", ended.tokens)
	}
}

// TestADescribingAgentThatStopsGoesOnAfterAMessage reminds an agent whose turn ended early, and gives
// the share to another agent when the reminders bring nothing.
func TestADescribingAgentThatStopsGoesOnAfterAMessage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job := f.batches(1)
	f.until("the agent works", func() bool { return f.inState(job, shareWorking) == 1 })
	first := f.shares(job)[0]
	f.describe(first.agentID, batch(trimmed(first.items[:4]))...)
	f.turnEnds(first.agentID, f.machine)
	f.until("the agent is asked to go on", func() bool { _, sends := f.chats.counts(); return sends == 1 })
	if message := f.chats.lastSend(); message.chatID != first.chatID || !strings.Contains(message.text, "6 items of your batch") {
		t.Fatalf("The message is %+v", message)
	}
	for round := 2; f.shares(job)[0].agentID == first.agentID && f.shares(job)[0].state == shareWorking; round++ {
		if round > describeStalls+2 {
			t.Fatal("An agent without progress keeps its share.")
		}
		f.turnEnds(first.agentID, f.machine)
		f.until("the server reacts", func() bool {
			share := f.shares(job)[0]
			return share.state != shareWorking || share.turnsEnded == 0
		})
	}
	f.until("another agent has the share", func() bool { share := f.shares(job)[0]; return share.state == shareWorking && share.attempts == 2 })
	// It sees only what is missing.
	second := f.shares(job)[0]
	if text := f.describers()[1].text; !strings.Contains(text, "It has 6 items") {
		t.Fatalf("The second agent is told %s", text)
	}
	if text := f.describe(first.agentID, batch(trimmed(first.items[4:5]))...).GetRefusal().GetSentence(); text != toolNotYours {
		t.Fatalf("The agent that lost its share still describes: %q", text)
	}
	f.describe(second.agentID, batch(trimmed(second.items[4:]))...)
	f.turnEnds(second.agentID, f.machine)
	if ended := f.ended(job); ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The map is not complete: %q", ended.incompleteSentence)
	}
}

// TestAnAccountWithoutUsageEndsTheWaitingShares asks no further agent of an account that cannot
// answer, lets the running ones finish, and says why the map is partial.
func TestAnAccountWithoutUsageEndsTheWaitingShares(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job, _ := f.sharing(300)
	f.until("four agents work", func() bool { return f.inState(job, shareWorking) == shareAgents })
	shares := f.shares(job)
	f.turnEndsWith(shares[0].agentID, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	f.until("the waiting batches are left", func() bool { return f.inState(job, shareLeft) >= 26 })
	for _, share := range shares[1:4] {
		f.workThrough(job, share.agentID)
	}
	ended := f.ended(job)
	if len(f.describers()) != 4 || ended.descriptionsDone != 30 || !strings.Contains(ended.incompleteSentence, "The agent's account has no usage left.") {
		t.Fatalf("%d agents started, %d descriptions, %q", len(f.describers()), ended.descriptionsDone, ended.incompleteSentence)
	}
}

func TestSharesContinueAfterARestartAndEndWithACancel(t *testing.T) {
	t.Parallel()
	onBothStores(t, sharesContinueAfterARestartAndEndWithACancel)
}

// sharesContinueAfterARestartAndEndWithACancel keeps the agents over a restart of the server, starts
// none twice, and stops them all when the person cancels.
func sharesContinueAfterARestartAndEndWithACancel(t *testing.T, f *fixture) {
	job := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(job, shareWorking) == 2 })
	before := f.shares(job)
	f.stop()
	f.describe(before[0].agentID, batch(trimmed(before[0].items[:5]))...)
	f.restart()
	f.until("the job goes on", func() bool { return f.job(job).owner == f.svc.instance })
	f.workThrough(job, before[0].agentID)
	f.until("the first share is done", func() bool { return f.shares(job)[0].state == shareDone })
	if n := len(f.describers()); n != 2 {
		t.Fatalf("%d agents started, want no second start after the restart", n)
	}
	f.cancel(job)
	ended := f.ended(job)
	if !slices.Contains(f.chats.interrupted(), before[1].chatID) || f.shares(job)[1].open() {
		t.Fatalf("The cancel left an agent running: %v %+v", f.chats.interrupted(), f.shares(job)[1])
	}
	if ended.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED {
		t.Fatalf("The job ended as %v", ended.state)
	}
	if text := f.describe(before[1].agentID, batch(trimmed(before[1].items[:1]))...); text.GetArchitecture().GetAccepted() {
		t.Fatal("An agent of a cancelled job still describes.")
	}
	// The last turn of a stopped agent still counts.
	f.usage(before[1].agentID, 1, 70, 70, "1000000")
	f.turnEnds(before[1].agentID, f.machine)
	if tokens := f.job(job).tokens; tokens != 70 {
		t.Fatalf("The job counts %d tokens, want 70", tokens)
	}
}

// TestAFullMachineCostsAShareNoAttempt waits for a free place while another agent of the job works.
func TestAFullMachineCostsAShareNoAttempt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.chats.describerMax = 1
	job := f.batches(2 * agentItems / batchSize)
	f.until("one agent works", func() bool { return f.inState(job, shareWorking) == 1 })
	time.Sleep(4 * f.limits.OfflineGrace)
	shares := f.shares(job)
	if shares[1].state != shareWaiting || shares[1].attempts != 0 {
		t.Fatalf("A full machine cost an attempt: %s %d", shares[1].state, shares[1].attempts)
	}
	f.workThrough(job, shares[0].agentID)
	f.until("the second agent starts", func() bool { return len(f.describers()) == 2 })
}

// TestAMachineThatChecksItsAgentsCostsAShareNoAttempt has a runner that connected again and has not
// reported its running agents.
func TestAMachineThatChecksItsAgentsCostsAShareNoAttempt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	refuse := func(err error) {
		f.chats.mu.Lock()
		defer f.chats.mu.Unlock()
		f.chats.describerErr = err
	}
	refuse(&unreached{cause: machines.ErrNotReady})
	job := f.batches(2 * agentItems / batchSize)
	time.Sleep(6 * f.limits.OfflineGrace)
	for _, share := range f.shares(job) {
		if share.state != shareWaiting || share.attempts != 0 {
			t.Fatalf("A runner that checks its agents cost batch %d an attempt: %s %d", share.number, share.state, share.attempts)
		}
	}
	refuse(nil)
	f.until("the agents start", func() bool { return len(f.describers()) == shareAgents })
}

func TestTheDedicatedAgentDescribesWhenNoPlaceIsFree(t *testing.T) {
	t.Parallel()
	onBothStores(t, theDedicatedAgentDescribesWhenNoPlaceIsFree)
}

// theDedicatedAgentDescribesWhenNoPlaceIsFree has a machine on which the dedicated agent holds the
// only place, so no describing agent can ever start.
func theDedicatedAgentDescribesWhenNoPlaceIsFree(t *testing.T, f *fixture) {
	f.chats.describerErr = &unreached{cause: machines.ErrAgentLimitReached}
	job, paths := f.sharing(120)
	f.turnEnds("agent-1", f.machine)
	f.until("the dedicated agent describes", func() bool { return f.job(job).describeRounds == 1 })
	for start := 0; start < len(paths); start += 40 {
		if result := f.describe("agent-1", batch(paths[start:start+40])...).GetArchitecture(); !result.GetAccepted() {
			t.Fatalf("The dedicated agent may not describe: %s", result.GetText())
		}
	}
	if ended := f.ended(job); ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || len(f.describers()) != 0 {
		t.Fatalf("The map is not complete: %q", ended.incompleteSentence)
	}
}

func TestAnAgentKeepsItsPlaceUntilItsEndIsConfirmed(t *testing.T) {
	t.Parallel()
	onBothStores(t, anAgentKeepsItsPlaceUntilItsEndIsConfirmed)
}

// anAgentKeepsItsPlaceUntilItsEndIsConfirmed starts no fifth agent while an agent that was told to
// stop still runs, also when that agent belongs to the job before.
func anAgentKeepsItsPlaceUntilItsEndIsConfirmed(t *testing.T, f *fixture) {
	job, _ := f.sharing(300)
	f.until("four agents work", func() bool { return f.inState(job, shareWorking) == shareAgents })
	f.chats.set(func(c *fakeChats) { c.slow = true })
	first := f.shares(job)[0]
	f.workThrough(job, first.agentID)
	f.until("the first agent is told to stop", func() bool { return slices.Contains(f.chats.interrupted(), first.chatID) })
	time.Sleep(4 * f.limits.OfflineGrace)
	if n := len(f.describers()); n != shareAgents {
		t.Fatalf("%d agents started while four still ran", n)
	}
	f.chats.set(func(c *fakeChats) { c.ended = map[string]bool{first.chatID: true} })
	f.until("the fifth agent starts", func() bool { return len(f.describers()) == 5 })

	// Four agents of a cancelled job still run, so the next job starts none.
	f.cancel(job)
	f.ended(job)
	retried, err := f.retry()
	if err != nil {
		t.Fatal(err)
	}
	next := retried.GetJob().GetId()
	f.until("the retry describes", func() bool { return len(f.shares(next)) == 24 })
	time.Sleep(4 * f.limits.OfflineGrace)
	if n := len(f.describers()); n != 5 {
		t.Fatalf("The retry started %d agents while four of the job before still ran", n-5)
	}
	// Nor do they hold their places for ever.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE architecture_shares SET since = $2 WHERE job_id = $1`, job, time.Now().Add(-time.Hour))
		return err
	})
	f.until("the retry has its agents", func() bool { return f.inState(next, shareWorking) == shareAgents })
}

func TestARemovedMachineEndsTheDescribing(t *testing.T) {
	t.Parallel()
	onBothStores(t, aRemovedMachineEndsTheDescribing)
}

// aRemovedMachineEndsTheDescribing ends the job as partial, because the machine never comes back.
func aRemovedMachineEndsTheDescribing(t *testing.T, f *fixture) {
	job := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(job, shareWorking) == 2 })
	f.describe(f.shares(job)[0].agentID, batch(trimmed(f.shares(job)[0].items[:4]))...)
	f.hub.set(func(h *fakeHub) { h.offline = map[string]bool{f.machine: true} })
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM machines WHERE id = $1", f.machine)
		return err
	})
	ended := f.ended(job)
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || ended.descriptionsDone != 4 ||
		!strings.Contains(ended.incompleteSentence, MachineRemoved) {
		t.Fatalf("The job ended as %v with %d descriptions: %q", ended.analysis, ended.descriptionsDone, ended.incompleteSentence)
	}
}

func TestASignedOutAccountStartsNoFurtherAgent(t *testing.T) {
	t.Parallel()
	onBothStores(t, aSignedOutAccountStartsNoFurtherAgent)
}

// aSignedOutAccountStartsNoFurtherAgent finds a turn that ended signed out together with the end of
// its agent, after a restart of the server.
func aSignedOutAccountStartsNoFurtherAgent(t *testing.T, f *fixture) {
	job, _ := f.sharing(300)
	f.until("four agents work", func() bool { return f.inState(job, shareWorking) == shareAgents })
	f.stop()
	shares := f.shares(job)
	f.turnEndsWith(shares[0].agentID, linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT)
	f.chats.set(func(c *fakeChats) { c.ended = map[string]bool{shares[0].chatID: true} })
	f.restart()
	f.until("the first and the waiting batches are left", func() bool { return f.inState(job, shareLeft) == 27 })
	if n := len(f.describers()); n != shareAgents {
		t.Fatalf("%d agents started, want none after the four", n)
	}
}

// TestAnAccountThatRefusesAStartEndsEveryShare covers an account that the server knows to be signed
// out, and one whose sign-in fails on the machine when the first agent starts.
func TestAnAccountThatRefusesAStartEndsEveryShare(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		starts  int
		prepare func(*fakeChats)
	}{
		"known to the server": {1, func(c *fakeChats) { c.describerErr = &unreached{cause: machines.ErrAccountRefused} }},
		// Both agents start before the first one is known to have failed.
		"found by the machine": {2, func(c *fakeChats) {
			c.endCause, c.ended = HarnessSignedOut, map[string]bool{"describer-1": true, "describer-2": true}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			test.prepare(f.chats)
			job := f.batches(2)
			ended := f.ended(job)
			tried := 0
			for _, share := range f.shares(job) {
				tried += share.attempts
			}
			if tried != test.starts || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL {
				t.Fatalf("%d starts were tried with an account that cannot answer: %q", tried, ended.incompleteSentence)
			}
		})
	}
}

// TestASmallMapStartsNoExtraAgent leaves one batch to the dedicated agent.
func TestASmallMapStartsNoExtraAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	job, paths := f.sharing(40)
	if result := f.describe("agent-1", batch(paths)...).GetArchitecture(); !result.GetAccepted() {
		t.Fatalf("The dedicated agent may not describe a small map: %s", result.GetText())
	}
	if ended := f.ended(job); ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || len(f.describers()) != 0 || len(f.shares(job)) != 0 {
		t.Fatalf("A small map used %d extra agents: %q", len(f.describers()), ended.incompleteSentence)
	}
}

// TestAQuietAgentLosesItsBatch stops an agent that calls no tool, gives the rest of its batch to a
// fresh agent although the end of the first one is never confirmed, and leaves the agents that work
// alone.
func TestAQuietAgentLosesItsBatch(t *testing.T) {
	t.Parallel()
	onBothStores(t, aQuietAgentLosesItsBatch)
}

func aQuietAgentLosesItsBatch(t *testing.T, f *fixture) {
	f.limits.Quiet, f.limits.StopGrace = 1500*time.Millisecond, 300*time.Millisecond
	f.chats.set(func(c *fakeChats) { c.slow = true })
	job := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(job, shareWorking) == 2 })
	shares := f.shares(job)
	quiet, busy := shares[0], shares[1]
	f.describe(quiet.agentID, batch(trimmed(quiet.items[:3]))...)
	f.until("a fresh agent has the batch", func() bool {
		f.lookup(busy.agentID)
		share := f.shares(job)[0]
		return share.state == shareWorking && share.agentID != quiet.agentID
	})
	if !slices.Contains(f.chats.interrupted(), quiet.chatID) || slices.Contains(f.chats.interrupted(), busy.chatID) {
		t.Fatalf("The agents %v were stopped, want only the quiet one", f.chats.interrupted())
	}
	fresh := f.shares(job)[0]
	if text := f.describers()[2].text; !strings.Contains(text, "It has 7 items") || fresh.attempts != 2 {
		t.Fatalf("The fresh agent is told %s", text)
	}
	f.describe(fresh.agentID, batch(trimmed(fresh.items[3:]))...)
	f.describeShare(busy)
	f.turnEnds(fresh.agentID, f.machine)
	f.turnEnds(busy.agentID, f.machine)
	if ended := f.ended(job); ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The map is not complete: %q", ended.incompleteSentence)
	}
}

// TestQuietCountsOnlyWhileTheRunnerIsConnected decides the moves of a batch whose agent sent nothing.
func TestQuietCountsOnlyWhileTheRunnerIsConnected(t *testing.T) {
	t.Parallel()
	s := &Service{limits: Limits{}.withDefaults()}
	now := time.Now()
	for name, test := range map[string]struct {
		heard, present time.Duration
		online, stops  bool
	}{
		"quiet":                        {15 * time.Minute, time.Hour, true, true},
		"working":                      {14 * time.Minute, time.Hour, true, false},
		"the runner is away":           {time.Hour, 0, false, false},
		"the runner is back for a bit": {time.Hour, 14 * time.Minute, true, false},
	} {
		share := shareRow{state: shareWorking, attempts: 1, since: now.Add(-test.heard)}
		_, moves := s.move(&share, shareLook{missing: 5}, now, now.Add(-test.present), test.online, true)
		if moves != test.stops || moves && (share.state != shareStopping || share.result != shareWaiting) {
			t.Errorf("%s: moves %t to %s %s", name, moves, share.state, share.result)
		}
	}
}

// TestNextBatchStaysInItsArea picks the batch of the agent's own area first, and otherwise one of an
// area in which no other agent works.
func TestNextBatchStaysInItsArea(t *testing.T) {
	t.Parallel()
	now := time.Now()
	shares := []shareRow{
		{area: "Jobs", state: shareWorking},
		{area: "Jobs", state: shareWaiting},
		{area: "Pages", state: shareWaiting, since: now.Add(time.Minute)},
		{area: "Forms", state: shareWaiting},
		{area: "Orders", state: shareWaiting},
	}
	for area, want := range map[string]int{"Orders": 4, "Jobs": 1, "Pages": 3, "": 3} {
		if got := nextBatch(shares, area, now); got != want {
			t.Errorf("An agent of %q takes the batch %d, want %d", area, got, want)
		}
	}
}

// TestADescribingStepRunsWhileDescriptionsArrive measures the time limit from the last description.
func TestADescribingStepRunsWhileDescriptionsArrive(t *testing.T) {
	t.Parallel()
	onBothStores(t, aDescribingStepRunsWhileDescriptionsArrive)
}

func aDescribingStepRunsWhileDescriptionsArrive(t *testing.T, f *fixture) {
	id := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(id, shareWorking) == 2 })
	job := f.job(id)
	started := *job.describingStartedAt
	deadline, err := f.svc.describeDeadline(t.Context(), job)
	if err != nil || !deadline.Equal(started.Add(f.svc.describeLimit())) {
		t.Fatalf("Before the first description the step ends at %v, %v", deadline, err)
	}
	time.Sleep(20 * time.Millisecond)
	f.describe(f.shares(id)[0].agentID, batch(trimmed(f.shares(id)[0].items[:1]))...)
	if later, err := f.svc.describeDeadline(t.Context(), job); err != nil || !later.After(deadline) {
		t.Fatalf("A description did not extend the step: %v, %v", later, err)
	}
}

// TestACauseOfEveryAgentEndsTheQueue stops starting agents when each one fails, long before every
// batch had its attempts.
func TestACauseOfEveryAgentEndsTheQueue(t *testing.T) {
	t.Parallel()
	shares := make([]shareRow, 30)
	for i := range shares {
		shares[i].items = make([]string, batchSize)
	}
	for i := range 11 {
		shares[i%8].earlier = append(shares[i%8].earlier, fmt.Sprint(i))
	}
	if _, spent := agentsSpent(shares); spent {
		t.Fatal("Eleven agents without a batch spend the queue.")
	}
	shares[9].earlier, shares[9].cause = []string{"11"}, "The agent's turn errored."
	if cause, spent := agentsSpent(shares); !spent || cause != "The agent's turn errored." {
		t.Fatalf("Twelve agents without a batch do not spend the queue: %q", cause)
	}
	shares[10].state, shares[10].earlier = shareDone, []string{"3", "12"}
	if _, spent := agentsSpent(shares); spent {
		t.Fatal("An agent that completes a batch lets no further agent start.")
	}
}

// TestSplitSharesKeepsAreasTogether groups small areas, and cuts only an area larger than a batch.
func TestSplitSharesKeepsAreasTogether(t *testing.T) {
	t.Parallel()
	var pending []graph.PendingItem
	for _, area := range []struct {
		name string
		n    int
	}{{"Pages", 4}, {"Forms", 5}, {"Orders", 7}, {"Jobs", 23}, {"Tools", 5}, {"", 3}} {
		for i := range area.n {
			pending = append(pending, graph.PendingItem{Item: fmt.Sprintf("f:%s/%d", area.name, i), Area: area.name})
		}
	}
	var got []string
	total := 0
	for _, share := range splitShares(pending) {
		got = append(got, fmt.Sprintf("%s=%d", share.area, len(share.items)))
		total += len(share.items)
	}
	want := []string{"Pages, Forms=9", "Orders=7", "Jobs=7", "Jobs=8", "Jobs=8", "Tools, Files outside every area=8"}
	if !slices.Equal(got, want) || total != len(pending) {
		t.Fatalf("The shares are %q, want %q", got, want)
	}
}

func TestAnItemMayBeLeftWithoutADescription(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, anItemMayBeLeftWithoutADescription)
}

// anItemMayBeLeftWithoutADescription lets an agent leave out what it cannot describe. A few such
// items keep the map complete. Many make it partial with an honest sentence, and a retry asks again.
func anItemMayBeLeftWithoutADescription(t *testing.T, f *fixture) {
	scan, workers := workerScan("1111111111111111111111111111111111111111")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	var blank []*lgtmv1.ArchitecturePlanDescription
	for _, path := range workers[:20] {
		blank = append(blank, &lgtmv1.ArchitecturePlanDescription{Item: path})
	}
	result := f.describe("agent-1", blank...).GetArchitecture()
	if !result.GetAccepted() || !strings.Contains(result.GetText(), "Left 20 items without one") || !strings.Contains(result.GetText(), "0 of 80") {
		t.Fatalf("Items without a description were not accepted: %s", result.GetText())
	}
	if text := f.describe("agent-1").GetArchitecture().GetText(); strings.Contains(text, workers[0]+"\n") || strings.Contains(text, workers[0]+" ") {
		t.Fatalf("An item that was left out is asked for again: %s", text)
	}
	four := []string{"web/src/main.tsx", "web/src/api/client.ts", "server/main.go", "server/orders/store.go"}
	describeEvery(t, f, "agent-1", append(four, workers[20:]...))
	job := f.ended(started.GetId())
	const sentence = "The agent left 20 of 100 important files and routes without a description."
	if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || !strings.Contains(job.incompleteSentence, sentence) {
		t.Fatalf("The map does not say that 20 items have no description: %v %q", job.analysis, job.incompleteSentence)
	}

	// The retry asks for them again, and one that stays out does not keep the map partial.
	retried, err := f.retry()
	if err != nil {
		t.Fatal(err)
	}
	id := retried.GetJob().GetId()
	f.until("the retry describes", func() bool { return f.job(id).describing() && f.job(id).describeRounds == 1 })
	if needed := f.job(id).descriptionsNeeded; needed != 100 {
		t.Fatalf("The retry needs %d descriptions, want all 100", needed)
	}
	agent := f.state(f.repo).GetAgentId()
	f.describe(agent, blank[:1]...)
	describeEvery(t, f, agent, workers[1:20])
	if again := f.ended(id); again.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("One item without a description keeps the map partial: %q", again.incompleteSentence)
	}
}

// TestFillInDescriptionsAreRefusedByTheTool refuses a batch in which only the names differ, says
// what to do, and accepts the batch when the agent leaves the items out.
func TestFillInDescriptionsAreRefusedByTheTool(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	scan, workers := workerScan("1111111111111111111111111111111111111111")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	f.submit("agent-1", realPlan())
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	names := strings.Fields("invoice coupon parcel refund basket voucher pallet receipt stamp order crate rebate sample ticket swap gift ledger tariff permit badge")
	var filled []*lgtmv1.ArchitecturePlanDescription
	for i, name := range names {
		filled = append(filled, description(workers[i], strings.ToUpper(name[:1])+name[1:]+" coordination helpers",
			"Coordinates the "+name+" behavior needed for organized project work."))
	}
	result := f.describe("agent-1", filled...).GetArchitecture()
	if result.GetAccepted() || !strings.Contains(result.GetText(), "Refused 20") || !strings.Contains(result.GetText(), "architecture_read_source") ||
		!strings.Contains(result.GetText(), "without a name and a sentence") {
		t.Fatalf("Fill-in descriptions were accepted: %s", result.GetText())
	}
	if n := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1`, f.repo); n != 0 {
		t.Fatalf("%d fill-in descriptions were saved", n)
	}
}

// describingReal starts an analysis of 100 files with the real graph and returns the job and the
// files of the worker folder.
func (f *fixture) describingReal() (string, []string) {
	f.t.Helper()
	scan, workers := workerScan("1111111111111111111111111111111111111111")
	f.hub.set(func(h *fakeHub) { h.next = scan })
	started := f.startJob(true, false)
	f.planning(started.GetId())
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
		f.t.Fatalf("The plan was refused: %s", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	return started.GetId(), workers
}

var realFiles = []string{"web/src/main.tsx", "web/src/api/client.ts", "server/main.go", "server/orders/store.go"}

func TestAnEmptyEntryNeverErasesADescription(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, anEmptyEntryNeverErasesADescription)
}

func anEmptyEntryNeverErasesADescription(t *testing.T, f *fixture) {
	job, workers := f.describingReal()
	describeEvery(t, f, "agent-1", append(slices.Clone(realFiles), workers...))
	f.ended(job)
	var blank []*lgtmv1.ArchitecturePlanDescription
	for _, path := range realFiles {
		blank = append(blank, &lgtmv1.ArchitecturePlanDescription{Item: path})
	}
	result := f.describe("agent-1", blank...).GetArchitecture()
	if !strings.Contains(result.GetText(), toolSettled) {
		t.Fatalf("The agent is not told that nothing changed: %s", result.GetText())
	}
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || info.GetDescriptionsDone() != 100 {
		t.Fatalf("Empty entries changed the map: %v %d", info.GetAnalysis(), info.GetDescriptionsDone())
	}
}

// TestADuplicateInABatchHidesNoFiller refuses seven fill-in texts although the batch repeats the
// first item with another sentence, and keeps a description when an empty entry follows it.
func TestADuplicateInABatchHidesNoFiller(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	_, workers := f.describingReal()
	var filled []*lgtmv1.ArchitecturePlanDescription
	for i, name := range strings.Fields("invoice coupon parcel refund basket voucher pallet") {
		filled = append(filled, description(workers[i], "The "+name, "Coordinates the "+name+" behavior needed for organized project work."))
	}
	filled = append(filled, description(workers[0], "Short", "Too short."))
	text := f.describe("agent-1", filled...).GetArchitecture().GetText()
	if !strings.Contains(text, "Saved 0 descriptions") || !strings.Contains(text, "Refused 8") || !strings.Contains(text, toolTwice) {
		t.Fatalf("The batch was not refused as a whole: %s", text)
	}
	label, summary := distinctText(5)
	text = f.describe("agent-1", description(workers[0], label, summary), &lgtmv1.ArchitecturePlanDescription{Item: workers[0]}).GetArchitecture().GetText()
	if !strings.Contains(text, "Saved 1 descriptions") || !strings.Contains(text, "1 of 100") {
		t.Fatalf("The empty entry removed the description before it: %s", text)
	}
}

func TestAMapOfEarlierRulesIsJudgedAgain(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, aMapOfEarlierRulesIsJudgedAgain)
}

// aMapOfEarlierRulesIsJudgedAgain has a map that an earlier server called complete with fill-in
// texts. The next start says that it is partial and offers a retry, and each refused text stays
// refused until it is replaced.
func aMapOfEarlierRulesIsJudgedAgain(t *testing.T, f *fixture) {
	job, workers := f.describingReal()
	describeEvery(t, f, "agent-1", append(slices.Clone(realFiles), workers...))
	graphID := f.ended(job).graphID
	names := strings.Fields("invoice coupon parcel refund basket voucher pallet")
	filler := func(i int) *lgtmv1.ArchitecturePlanDescription {
		return description(workers[i], "The "+names[i], "Coordinates the "+names[i]+" behavior needed for organized project work.")
	}
	f.stop()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		for i := range names {
			d := filler(i)
			if _, err := tx.Exec(ctx, `UPDATE architecture_descriptions SET label = $2, summary = $3, technical = '' WHERE item = $1`,
				"f:"+workers[i], d.GetLabel(), d.GetSummary()); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET rules = 0 WHERE id = $1`, graphID)
		return err
	})
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The earlier server did not call the map complete: %v", info.GetAnalysis())
	}
	f.restart()
	state := f.state(f.repo)
	if info := state.GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL ||
		info.GetDescriptionsDone() != 93 || info.GetDescriptionsRequired() != 100 || !state.GetJob().GetRetryAvailable() {
		t.Fatalf("The map still claims %v with %d of %d, retry %v", info.GetAnalysis(), info.GetDescriptionsDone(), info.GetDescriptionsRequired(),
			state.GetJob().GetRetryAvailable())
	}
	label, summary := distinctText(130)
	if text := f.describe("agent-1", description(workers[0], label, summary)).GetArchitecture().GetText(); !strings.Contains(text, "94 of 100") {
		t.Fatalf("Replacing one text changed the others: %s", text)
	}
	if text := f.describe("agent-1", filler(1)).GetArchitecture().GetText(); !strings.Contains(text, "Refused 1") || !strings.Contains(text, "94 of 100") {
		t.Fatalf("A refused text was accepted when it came again: %s", text)
	}
}

func TestTheAgentsReadTheCheckoutOfTheJob(t *testing.T) {
	t.Parallel()
	onBothStores(t, theAgentsReadTheCheckoutOfTheJob)
}

// theAgentsReadTheCheckoutOfTheJob has the job of an import, whose checkout is a worktree, and a
// folder of the repository that moves meanwhile. A read after the job uses the folder.
func theAgentsReadTheCheckoutOfTheJob(t *testing.T, f *fixture) {
	job := f.batches(2)
	f.until("both agents work", func() bool { return f.inState(job, shareWorking) == 2 })
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET checkout_path = '/work/import' WHERE id = $1`, job); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE repository_folders SET resolved_path = '/work/moved' WHERE id = $1`, f.folder)
		return err
	})
	grant := func(agent string) string {
		t.Helper()
		return f.tool(agent, f.machine, readSource("server/part000.go", 1, 10)).GetArchitecture().GetSource().GetCheckoutPath()
	}
	for _, agent := range []string{"agent-1", f.shares(job)[0].agentID} {
		if path := grant(agent); path != "/work/import" {
			t.Errorf("%s reads %q, want the checkout of the job", agent, path)
		}
	}
	for _, share := range f.shares(job) {
		f.describeShare(share)
	}
	f.ended(job)
	if path := grant("agent-1"); path != "/work/moved" {
		t.Errorf("After the job the agent reads %q, want the folder", path)
	}
}
