package linktest

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The checks T3 and T4 of sprint 7: the lead hears of its workers without asking.
//
// The stall case shortens the server's stall of 10 minutes through the field WorkerStall of
// app.Limits, and its sweep through AgentSweep. No case waits for a limit of the product.
func TestSprintSevenNotices(t *testing.T) {
	t.Run("SteersWorkingLead", parallel(testSprintSevenNoticeSteers))
	t.Run("BeginsTurnOfIdleLead", parallel(testSprintSevenNoticeBeginsTurn))
	t.Run("Stall", parallel(testSprintSevenStall))
	t.Run("StopWorker", parallel(testSprintSevenStopWorker))
}

const (
	sprintSevenAnswer     = "the worker finished its task"
	sprintSevenStall      = 2 * time.Second
	sprintSevenStallSweep = 250 * time.Millisecond
)

// notices waits until the lead's thread holds a notice about the worker, and returns them all.
func (f *sprintSevenFixture) notices(t *testing.T, lead, worker, what string) []*webv1.ThreadItem {
	t.Helper()
	items := f.waitThread(t, lead, what, func(items []*webv1.ThreadItem) bool {
		return len(sprintSevenNotices(items, worker)) > 0
	})
	return sprintSevenNotices(items, worker)
}

// T3. A worker finishes while the lead works: the notice steers the lead's turn.
func testSprintSevenNoticeSteers(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
				sevenMark("called"), sevenSteered(1), sevenEcho("heard: "),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), sevenText(sprintSevenAnswer)}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven steered notice goal")
	f.started(t, leadStart, "started")
	worker := f.worker(t, lead)
	f.waitMarker(t, leadStart, "called")
	workerStart, _ := f.startAgentOf(t, worker.GetId())
	f.release(t, workerStart, "go")

	f.notices(t, lead, worker.GetId(), "the notice of the finished worker")
	// A notice is stored as sent. It shows as steered only after the runner reports
	// MessageDelivered, so its delivery is read once the lead's turn has ended.
	f.idle(t, lead)
	notices := sprintSevenNotices(f.thread(t, lead), worker.GetId())
	if len(notices) != 1 || notices[0].GetTurn() != 1 || notices[0].GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED {
		t.Fatal("The notice of the finished worker did not steer the working lead's turn.")
	}
	if !strings.Contains(notices[0].GetText(), sprintSevenAnswer) {
		t.Fatal("The notice of the finished worker did not hold the worker's answer.")
	}
	steers := sprintSixCalls(f.journal(t, leadStart), "_session/steering")
	if len(steers) != 1 || !strings.Contains(steers[0].text(t), sprintSevenAnswer) {
		t.Fatal("The notice did not reach the lead's stand-in once through the steering method.")
	}
}

// T3. A worker finishes while the lead is idle: the notice begins a turn. read_worker returns the
// same last answer.
func testSprintSevenNoticeBeginsTurn(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{
				{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
					sevenText("the lead waits for its builder")},
				{sevenCall(sprintSevenCall{Tool: "read_worker", ArgumentsFile: "read-arguments", Result: "read"}),
					sevenText("the lead read its builder")},
			}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), sevenText(sprintSevenAnswer)}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven idle notice goal")
	f.started(t, leadStart, "started")
	worker := f.worker(t, lead)
	f.writeArguments(t, leadStart, "read-arguments", map[string]any{"worker_id": worker.GetId()})
	f.idle(t, lead)
	// A notice to an idle lead is stored as sent, and reads as begun once the machine's receipt says
	// that the lead took it as the prompt of its own turn (Delivery receipt, rule 5, merged with wt/x6
	// on 2026-12-05). The relay holds the lead's next report of a delivery, which is that receipt.
	receipt := f.holds.hold(t, lead, "message_delivered")
	workerStart, _ := f.startAgentOf(t, worker.GetId())
	f.release(t, workerStart, "go")

	held, ok := lifecycleReceived(f.allLegs(), receipt.wait(t))
	notices := sprintSevenNotices(f.thread(t, lead), worker.GetId())
	if !ok || len(notices) != 1 || held.turn != notices[0].GetNumber() ||
		held.delivery != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
		t.Fatal("The relay did not hold the receipt of the one notice of the finished worker.")
	}
	notice := notices[0]
	if notice.GetTurn() != notice.GetNumber() || notice.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_SENT {
		t.Fatal("While its receipt was held, the notice of the finished worker did not read as sent in its own turn.")
	}
	if !strings.Contains(notice.GetText(), sprintSevenAnswer) {
		t.Fatal("The notice of the finished worker did not hold the worker's answer.")
	}
	receipt.open()
	begun := f.waitThread(t, lead, "the notice to read as begun on its receipt", func(items []*webv1.ThreadItem) bool {
		notices := sprintSevenNotices(items, worker.GetId())
		return len(notices) > 0 && notices[0].GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_SENT
	})
	if notices := sprintSevenNotices(begun, worker.GetId()); len(notices) != 1 || notices[0].GetNumber() != notice.GetNumber() ||
		notices[0].GetTurn() != notice.GetNumber() || notices[0].GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
		t.Fatal("The notice of the finished worker did not begin a turn of the idle lead.")
	}
	read := f.record(t, leadStart, "read")
	requireSprintSevenGiven(t, read)
	if !read.succeeded() || !strings.Contains(read.text(), sprintSevenAnswer) {
		t.Fatalf("read_worker did not return the worker's last answer: %s %s", read.Result, read.Error)
	}
	f.idle(t, lead)
	prompts := sprintSixCalls(f.journal(t, leadStart), "session/prompt")
	if len(prompts) != 2 || strings.Contains(prompts[0].text(t), sprintSevenAnswer) || !strings.Contains(prompts[1].text(t), sprintSevenAnswer) {
		t.Fatal("The notice was not written to the idle lead once, as the prompt of its next turn.")
	}
	if notices := sprintSevenNotices(f.thread(t, lead), worker.GetId()); len(notices) != 1 {
		t.Fatalf("The idle lead's thread holds %d notices of the finished worker, want one.", len(notices))
	}
}

// T4. A worker stand-in that stops writing gets one notice after the stall on the server's clock,
// and no second one in that turn.
func testSprintSevenStall(t *testing.T) {
	if !setSprintSevenServerField(&servertest.Options{}, sprintSevenStall, "Limits", "WorkerStall") {
		t.Fatal("app.Limits has no duration WorkerStall, so the check cannot shorten the stall of 10 minutes.")
	}
	f := newSprintSevenFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		o.Limits.AgentSweep = sprintSevenStallSweep
		setSprintSevenServerField(o, sprintSevenStall, "Limits", "WorkerStall")
	}})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
				sevenText("the lead waits for its builder"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenText("the builder begins"), {Stall: true}}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven stall goal")
	f.started(t, leadStart, "started")
	worker := f.worker(t, lead)
	working := f.workingWorker(t, worker.GetId())
	f.notices(t, lead, worker.GetId(), "the notice of the stalled worker")

	// The worker stays silent for several more stalls and sweeps. The lead hears of it once.
	deadline := time.Now().Add(3*sprintSevenStall + 4*sprintSevenStallSweep)
	for time.Now().Before(deadline) {
		if count := len(sprintSevenNotices(f.thread(t, lead), worker.GetId())); count > 1 {
			t.Fatalf("The lead heard %d times of one stall in one turn.", count)
		}
		time.Sleep(sprintSevenStallSweep)
	}
	latest := f.log.latest(worker.GetId())
	if latest.GetState() != webv1.AgentState_AGENT_STATE_WORKING || latest.GetActiveTurn() != working.GetActiveTurn() {
		t.Fatal("The stalled worker did not keep working on its turn.")
	}
}

// T4. A worker that is stopped with stop_worker gets the notice that it stopped.
func testSprintSevenStopWorker(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{
				{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
					sevenText("the lead waits for its builder")},
				{sevenCall(sprintSevenCall{Tool: "stop_worker", ArgumentsFile: "stop-arguments", Result: "stopped"}),
					sevenText("the lead asked its builder to stop")},
			}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenText("the builder begins"), {Stall: true}}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven stop goal")
	f.started(t, leadStart, "started")
	worker := f.worker(t, lead)
	f.workingWorker(t, worker.GetId())
	f.idle(t, lead)
	f.writeArguments(t, leadStart, "stop-arguments", map[string]any{"worker_id": worker.GetId()})
	if _, err := f.message(t, lead, "stop the builder"); err != nil {
		t.Fatalf("The owner's message to the idle lead was refused (%s).", connect.CodeOf(err))
	}
	stopped := f.record(t, leadStart, "stopped")
	requireSprintSevenGiven(t, stopped)
	if !stopped.succeeded() {
		t.Fatalf("stop_worker did not succeed: %s %s", stopped.Result, stopped.Error)
	}
	f.log.wait(t, sprintSixWait, "the worker to stop", worker.GetId(), func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	f.notices(t, lead, worker.GetId(), "the notice that the worker stopped")
}
