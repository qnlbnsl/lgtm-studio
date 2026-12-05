package linktest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestInteractiveWorkerReportsBothTerminalTurns(t *testing.T) {
	const goal = "The keeper types the first prompt."
	const owner = "Continue the terminal transcript check."
	// The storage test drives the stall clock directly. Keep stall wakes out of this two-turn check.
	const silence = time.Hour

	f := newSprintSevenFixture(t, lifecycleOptions{server: func(options *servertest.Options) {
		options.Limits.AgentSweep = 250 * time.Millisecond
		options.Limits.WorkerStall = silence
	}})
	copy, err := os.ReadFile(f.tools.AdapterPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.scripts, "claude"), copy, 0o700); err != nil {
		t.Fatal(err)
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{
				sevenMark("before-worker"), sevenWait("spawn-worker"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "worker",
					Arguments: sprintSevenStartArguments("builder", goal, nil)}),
				sevenText("The lead started a worker."),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "Start the transcript worker.")
	f.waitMarker(t, leadStart, "before-worker")
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{
		Settings: &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
			Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
		}}},
	})); err != nil {
		t.Fatal(err)
	}
	f.release(t, leadStart, "spawn-worker")
	worker := f.worker(t, lead).GetId()
	_, start := f.startAgentOf(t, worker)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The worker started in %s. Want the interactive mode.", start.GetRunMode())
	}
	f.waitThread(t, worker, "the answer to the keeper's prompt", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetTurn() == 1 && item.GetText() == "answer to "+goal
		})
	})
	f.idle(t, worker)

	// This base requires the owner to hold the terminal before forwarding keys.
	if _, err := f.agents.TakeOverAgent(t.Context(), keyed(&webv1.TakeOverAgentRequest{
		AgentId: worker, ControlRevision: f.log.latest(worker).GetControlRevision(),
	})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	keys := lgtmv1connect.NewTerminalServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	stream, err := keys.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: start.GetTerminalId()}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() || stream.Msg().GetAttached() == nil {
		t.Fatalf("The terminal did not attach. %v", stream.Err())
	}
	attachID := stream.Msg().GetAttached().GetAttachId()
	// A page of an agent's terminal holds the input only after it takes it.
	if _, err := keys.TakeOverTerminal(ctx, connect.NewRequest(&webv1.TakeOverTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attachID,
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.WriteTerminal(ctx, connect.NewRequest(&webv1.WriteTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attachID, Sequence: 1, Data: []byte(owner + "\r"),
	})); err != nil {
		t.Fatal(err)
	}

	var turn uint64
	f.waitThread(t, worker, "the terminal owner's prompt and answer in a second turn", func(items []*webv1.ThreadItem) bool {
		turn = 0
		for _, item := range items {
			if item.GetText() == owner && item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER &&
				item.GetNumber() == item.GetTurn() && item.GetTurn() > 1 {
				turn = item.GetTurn()
			}
			if turn != 0 && item.GetTurn() == turn && item.GetText() == "answer to "+owner {
				return true
			}
		}
		return false
	})
	f.idle(t, worker)
	f.waitThread(t, lead, "the lead's notice with the terminal worker's answer", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(sprintSevenNotices(items, worker), func(item *webv1.ThreadItem) bool {
			return strings.Contains(item.GetText(), "answer to "+owner)
		})
	})
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_stalls WHERE agent_id = $1 AND turn = $2)", worker, turn) {
		t.Fatal("A stall wake interrupted the paired transcript check.")
	}
	if got := scalar[int](t, f.db, "SELECT count(*) FROM usage_turns WHERE agent_id = $1 AND has_counts", worker); got != 2 {
		t.Fatalf("The ledger has %d turns with counts. Want both worker turns.", got)
	}
	if got := scalar[int64](t, f.db, "SELECT last_answer_turn FROM agents WHERE id = $1", worker); got != int64(turn) {
		t.Fatalf("The last answer belongs to turn %d. Want %d.", got, turn)
	}
}
