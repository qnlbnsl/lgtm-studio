package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSendNowOrder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		adapter := newReadingSession(t)
		defer adapter.close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		started := make(chan struct{})
		close(started)
		l := &lead{agent: runnerAgent, id: runnerStart, run: runnerRun, session: adapter.session,
			turn: finishedTurn(), startNumber: started, haltRead: make(chan struct{})}
		reports := &runnerLinkDouble{groupRelease: func(string) bool { return true }}
		r := &Runner{ctx: ctx, leads: map[string]*lead{runnerStart: l}, opts: Options{
			Emit: reports.emit, NewCancelTimer: func(time.Duration) (<-chan time.Time, func()) { return nil, func() {} },
		}}

		frames := make(chan string, 8)
		go func() {
			defer close(frames)
			scanner := bufio.NewScanner(adapter.input)
			for scanner.Scan() {
				frames <- scanner.Text()
			}
		}()
		requireFrame := func(method, text string) uint64 {
			t.Helper()
			synctest.Wait()
			select {
			case line := <-frames:
				var request struct {
					ID     uint64 `json:"id"`
					Method string `json:"method"`
					Params struct {
						Prompt []struct {
							Text string `json:"text"`
						} `json:"prompt"`
					} `json:"params"`
				}
				if err := json.Unmarshal([]byte(line), &request); err != nil || request.Method != method ||
					text != "" && (len(request.Params.Prompt) != 1 || request.Params.Prompt[0].Text != text) {
					t.Fatalf("The next adapter request must be %q with text %q, got %q.", method, text, line)
				}
				return request.ID
			default:
				t.Fatalf("The runner did not write %q to the adapter.", method)
				return 0
			}
		}
		admit := func(action *linkv1.Command) *runnerAction {
			return reports.dispatch(t, ctx, r, action, nil)
		}
		prompt := func(id string, item, order uint64, text string) *runnerAction {
			return admit(&linkv1.Command{Id: id, Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
				AgentId: runnerAgent, StartId: runnerStart, Turn: item, Text: text, DispatchOrder: order,
			}}})
		}
		cancelTurn := func(id string, turn uint64) {
			cancelled := admit(&linkv1.Command{Id: id, Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
				AgentId: runnerAgent, StartId: runnerStart, Turn: turn,
			}}})
			requireFrame("session/cancel", "")
			cancelled.require(t, runnerDone)
		}
		finishTurn := func(id uint64, reason string, turn uint64, outcome linkv1.TurnOutcome) {
			t.Helper()
			reply := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"stopReason\":%q}}\n", id, reason)
			if !adapter.send(reply) {
				t.Fatal("The runner did not read the adapter's terminal reply.")
			}
			synctest.Wait()
			if steerCount(reports.snapshot(), steerEndedWith(turn, outcome)) != 1 {
				t.Fatalf("The runner did not buffer the required end report for turn %d.", turn)
			}
		}
		requireNoFrame := func() {
			t.Helper()
			synctest.Wait()
			select {
			case line := <-frames:
				t.Fatalf("The runner wrote to the adapter before the server released the message: %s", line)
			default:
			}
		}

		initial := prompt("initial", 1, 0, runnerGoal)
		firstID := requireFrame("session/prompt", runnerGoal)
		initial.require(t, runnerDone)
		waiting := admit(&linkv1.Command{Id: "older-steer", Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
			AgentId: runnerAgent, StartId: runnerStart, Turn: 1, Item: 2, Text: "Older follow-up.", SteerOnly: true,
		}}})
		cancelTurn("cancel-for-send-now", 1)
		finishTurn(firstID, "cancelled", 1, runnerCancelled)
		requireNoFrame()
		waiting.require(t, runnerDone)
		requireSteerOrder(t, reports.snapshot(), steerEndedWith(1, runnerCancelled))

		priority := prompt("priority", 3, 10, "Override.")
		priorityID := requireFrame("session/prompt", "Override.")
		priority.require(t, runnerDone)
		requireNoFrame()
		finishTurn(priorityID, "end_turn", 3, runnerFinished)
		requireNoFrame()

		older := prompt("older", 2, 13, "Older follow-up.")
		olderID := requireFrame("session/prompt", "Older follow-up.")
		older.require(t, runnerDone)
		cancelTurn("cancel-older", 2)
		finishTurn(olderID, "cancelled", 2, runnerCancelled)
		prompt("duplicate-priority", 3, 10, "Override.").require(t, actionFailed)
		requireNoFrame()
		requireSteerOrder(t, reports.snapshot(),
			steerEndedWith(1, runnerCancelled),
			steerDelivered(3, deliveryBeganTurn), steerEnded(3),
			steerDelivered(2, deliveryBeganTurn), steerEndedWith(2, runnerCancelled))
	})
}
