package agents

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// queueFixture is a working agent whose machine restarts, on either database.
type queueFixture struct {
	t       *testing.T
	service *Service
	agent   reportLead
	chat    bool
	write   func(func(context.Context, *store.Tx) error) error
}

func (f *queueFixture) do(op func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.write(op); err != nil {
		f.t.Fatal(err)
	}
}

func queued[T any](f *queueFixture, query string, args ...any) T {
	f.t.Helper()
	var value T
	f.do(func(ctx context.Context, tx *store.Tx) error { return tx.QueryRow(ctx, query, args...).Scan(&value) })
	return value
}

func (f *queueFixture) say(text string) int64 {
	f.t.Helper()
	var item uint64
	f.do(func(ctx context.Context, tx *store.Tx) error {
		delivered, err := f.service.DeliverMessage(ctx, tx, f.agent.machine, f.agent.agent, ownerMessage, text)
		item = delivered.Item
		return err
	})
	return int64(item)
}

// commands returns the starts and the prompts that the agent's machine got.
func (f *queueFixture) commands() (starts []*linkv1.StartAgent, prompts []*linkv1.Prompt) {
	f.t.Helper()
	f.do(func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, "SELECT payload FROM link_commands WHERE machine_id = $1 ORDER BY seq", f.agent.machine)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var payload []byte
			if err := rows.Scan(&payload); err != nil {
				return err
			}
			command := new(linkv1.Command)
			if err := proto.Unmarshal(payload, command); err != nil {
				return err
			}
			if start := command.GetStartAgent(); start.GetAgentId() == f.agent.agent {
				starts = append(starts, start)
			}
			if prompt := command.GetPrompt(); prompt.GetAgentId() == f.agent.agent {
				prompts = append(prompts, prompt)
			}
		}
		return rows.Err()
	})
	return starts, prompts
}

// restart ends the agent with a restart of its machine and resumes it. The start fails when it never ran.
func (f *queueFixture) restart(ran bool) *linkv1.StartAgent {
	f.t.Helper()
	const reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED
	f.do(func(ctx context.Context, tx *store.Tx) error {
		if ran {
			return f.service.ApplyAgentEnded(ctx, tx, f.agent.machine, f.agent.ended(f.agent.run, reason))
		}
		return f.service.ApplyAgentStartFailed(ctx, tx, f.agent.machine, &linkv1.AgentStartFailed{
			AgentId: f.agent.agent, StartId: f.agent.start, RunId: recordsID(f.t), Reason: reason})
	})
	f.do(func(ctx context.Context, tx *store.Tx) error {
		return f.service.resumeMarkedAgents(ctx, tx, f.agent.machine)
	})
	return f.next()
}

func (f *queueFixture) next() *linkv1.StartAgent {
	f.t.Helper()
	f.agent.start = queued[string](f, "SELECT start_id FROM agents WHERE id = $1", f.agent.agent)
	starts, _ := f.commands()
	return starts[len(starts)-1]
}

func (f *queueFixture) started() {
	f.t.Helper()
	f.agent.run = recordsID(f.t)
	f.do(func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.agent.machine, f.agent.started(f.agent.run))
	})
}

func (f *queueFixture) delivered(item uint64, outcome linkv1.MessageDeliveryOutcome) {
	f.t.Helper()
	f.do(func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyMessageDelivered(ctx, tx, f.agent.machine, &linkv1.MessageDelivered{
			AgentId: f.agent.agent, StartId: f.agent.start, RunId: f.agent.run, Item: item, Outcome: outcome})
	})
}

func (f *queueFixture) turnEnded(turn uint64) {
	f.t.Helper()
	f.do(func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, f.agent.machine, &linkv1.TurnEnded{AgentId: f.agent.agent, StartId: f.agent.start,
			RunId: f.agent.run, Turn: turn, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
	})
}

// state returns the delivery of an item, and whether the message still waits.
func (f *queueFixture) state(item int64) string {
	f.t.Helper()
	return queued[string](f, `SELECT t.delivery || CASE WHEN EXISTS (SELECT 1 FROM agent_waiting_messages w
    WHERE w.agent_id = t.agent_id AND w.item = t.number) THEN ' waits' ELSE '' END
FROM thread_items t WHERE t.agent_id = $1 AND t.number = $2`, f.agent.agent, item)
}

const beganTurn = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN

// queueFixtures runs a test for a lead and a worker on PostgreSQL and for a chat on SQLite.
func queueFixtures(t *testing.T, test func(t *testing.T, f *queueFixture)) {
	t.Helper()
	for _, name := range []string{"lead", "worker"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := newSurvivalFixture(t)
			agent := f.leadReport
			if name == "worker" {
				started, err := f.start(t, WorkerStart{LeadID: agent.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
				if err != nil {
					t.Fatal(err)
				}
				agent = f.workerReport(t, started)
				f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStarted(ctx, tx, agent.machine, agent.started(agent.run))
				})
			}
			test(t, &queueFixture{t: t, service: f.service, agent: agent, write: func(op func(context.Context, *store.Tx) error) error {
				return f.write(t, agent.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error { return op(ctx, tx) })
			}})
		})
	}
	t.Run("chat on SQLite", func(t *testing.T) {
		t.Parallel()
		f := newArchitectureChatFixture(t)
		var agent string
		request := f.request("What is open?")
		request.Scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
		if err := f.write(t, func(ctx context.Context, tx *store.Tx) (err error) {
			agent, err = f.service.StartChat(ctx, tx, recordsID(t), request, "Brief.")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		test(t, &queueFixture{t: t, service: f.service, agent: f.report(t, agent), chat: true, write: func(op func(context.Context, *store.Tx) error) error {
			return f.write(t, op)
		}})
	})
}

// The owner's messages wait until a start has them. Two starts that never run carry the short messages and
// leave them in the queue, so the third one carries them again. The message that does not fit and the one
// after it go out on their own, in their order, after the opening turn. The agent gets each message once, and
// the thread shows one item for it.
func TestQueuedMessagesOutliveStartsThatNeverRan(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		long := strings.Repeat("Long. ", messageTextLimit/6)
		texts := []string{"Read the report first.", "Then close the task.", long, "Then stop."}
		var items []int64
		for _, text := range texts {
			items = append(items, f.say(text))
		}
		want := strings.Join([]string{restartMessage, repeatLine + "\n" + texts[0], repeatLine + "\n" + texts[1]}, "\n\n")
		var start *linkv1.StartAgent
		var opening uint64
		for i := range 4 {
			start = f.restart(i == 0)
			if start.GetGoal() != want {
				t.Fatalf("The start %d opens with %.400q.", i, start.GetGoal())
			}
			if i > 0 && start.GetOpeningTurn() != opening {
				t.Fatalf("The start %d shows the same opening again in turn %d, want %d.", i, start.GetOpeningTurn(), opening)
			}
			opening = start.GetOpeningTurn()
			for _, item := range items {
				if state := f.state(item); state != "sent waits" {
					t.Fatalf("After the start %d the item %d is %q.", i, item, state)
				}
			}
		}
		_, before := f.commands()
		f.started()
		f.delivered(opening, beganTurn)
		for i, item := range items {
			if state, want := f.state(item), []string{"steered", "steered", "sent waits", "sent waits"}[i]; state != want {
				t.Fatalf("With the start the item %d is %q, want %q.", item, state, want)
			}
		}
		for turn, i := opening, 2; i < 4; i++ {
			f.turnEnded(turn)
			turn = uint64(items[i])
			f.delivered(turn, beganTurn)
			if state := f.state(items[i]); state != "began_turn" {
				t.Fatalf("After its prompt the item %d is %q.", items[i], state)
			}
		}
		f.turnEnded(uint64(items[3]))
		_, prompts := f.commands()
		var sent []string
		for _, prompt := range prompts[len(before):] {
			sent = append(sent, strings.TrimPrefix(prompt.GetText(), sentRepeatLine+"\n"))
		}
		if !slices.Equal(sent, texts[2:]) {
			t.Fatalf("The agent got %d prompts after its opening turn.", len(sent))
		}
		for _, text := range texts {
			if shown := queued[int](f, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'user' AND text = $2", f.agent.agent, text); shown != 1 {
				t.Errorf("The thread shows the message %.20q %d times.", text, shown)
			}
		}
		if waits := queued[int](f, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1", f.agent.agent); waits != 0 {
			t.Errorf("%d messages still wait.", waits)
		}
		if state := queued[string](f, "SELECT state FROM agents WHERE id = $1", f.agent.agent); state != "idle" {
			t.Errorf("The agent is %q after its last turn.", state)
		}
	})
}

// A failure that LGTM Studio does not repair by itself leaves the owner's messages in the queue too, and the
// owner's next message follows them. A message of the full length that opened a start is delivered on its
// own when a new conversation has no room for it.
func TestResumeAfterAFailedStartDeliversEveryMessage(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		waited := f.say("Read the report first.")
		f.restart(true)
		fail := func() {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, f.agent.machine, &linkv1.AgentStartFailed{
					AgentId: f.agent.agent, StartId: f.agent.start, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED})
			})
		}
		resume := func(text string) *linkv1.StartAgent {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.resumeAgent(ctx, tx, f.agent.agent, text)
				return err
			})
			return f.next()
		}
		fail()
		first := repeatLine + "\n" + "Read the report first."
		start := resume("Then close the task.")
		if start.GetGoal() != first+"\n\nThen close the task." {
			t.Fatalf("The resume with a new message opens with %q.", start.GetGoal())
		}
		second := start.GetOpeningTurn()
		if shown := queued[int](f, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND text = $2 AND delivery = 'not_delivered'", f.agent.agent, restartMessage); shown != 1 {
			t.Fatal("The fixed text of the start that never ran is not shown as not delivered.")
		}
		fail()
		long := strings.Repeat("Long. ", messageTextLimit/6)
		start = resume(long)
		if start.GetGoal() != strings.Join([]string{carryOnMessage, first, "Then close the task."}, "\n\n") {
			t.Fatalf("The resume with a long message opens with %.400q.", start.GetGoal())
		}
		last := queued[int64](f, "SELECT max(item) FROM agent_waiting_messages WHERE agent_id = $1", f.agent.agent)
		f.started()
		f.delivered(start.GetOpeningTurn(), beganTurn)
		if a, b, c := f.state(waited), f.state(int64(second)), f.state(last); a != "steered" || b != "steered" || c != "sent waits" {
			t.Fatalf("The start leaves the messages %q, %q and %q.", a, b, c)
		}
		f.turnEnded(start.GetOpeningTurn())
		_, prompts := f.commands()
		if prompt := prompts[len(prompts)-1]; prompt.GetText() != long || prompt.GetTurn() != uint64(last) {
			t.Fatalf("The long message went out as %.60q.", prompt.GetText())
		}
	})
}

// A restart that cuts off a send gives the send back, so any number of restarts leaves the message in the
// queue. The budget of sends counts only what a running program refused or crashed on.
func TestARestartUsesNoSendOfAMessage(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		item := f.say("Read the report first.")
		f.do(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agent_waiting_messages SET dispatched = true, sends = $3 WHERE agent_id = $1 AND item = $2",
				f.agent.agent, item, messageSendLimit)
			return err
		})
		for i := range 5 {
			start := f.restart(i == 0)
			if start.GetGoal() != restartMessage+"\n\n"+repeatLine+"\nRead the report first." || f.state(item) != "sent waits" {
				t.Fatalf("The start %d opens with %q, and the message is %q.", i, start.GetGoal(), f.state(item))
			}
		}
	})
}

// An interactive program reads its opening message after its start, so only the receipt of that message
// confirms what the start carried. A withheld opening leaves every message to a prompt of its own.
func TestInteractiveStartKeepsWhatItCarriedUntilTheReceipt(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		if f.chat {
			return // A global chat has no terminal.
		}
		item := f.say("Read the report first.")
		start := f.restart(true)
		f.do(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET start_mode = $2, run_mode = $2 WHERE id = $1", f.agent.agent, modeInteractive)
			return err
		})
		f.started()
		if state := f.state(item); state != "sent waits" {
			t.Fatalf("Before the receipt the message is %q.", state)
		}
		f.delivered(start.GetOpeningTurn(), linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		_, prompts := f.commands()
		if len(prompts) == 0 || prompts[len(prompts)-1].GetText() != sentRepeatLine+"\nRead the report first." {
			t.Fatal("The message of the withheld opening did not go out on its own.")
		}
		f.delivered(uint64(item), beganTurn)
		if state := f.state(item); state != "began_turn" {
			t.Fatalf("After its receipt the message is %q.", state)
		}
	})
}

// A message to an idle agent opens a turn at once and has no row in the queue. When the machine restarts
// before any report about it, every later start carries it until one has it.
func TestAMessageToAnIdleAgentOutlivesARestart(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		if turn := queued[int64](f, "SELECT coalesce(active_turn, 0) FROM agents WHERE id = $1", f.agent.agent); turn != 0 {
			f.turnEnded(uint64(turn))
		}
		item := f.say("Read the report first.")
		for i := range 3 {
			start := f.restart(i == 0)
			if start.GetGoal() != restartMessage+"\n\n"+repeatLine+"\nRead the report first." || f.state(item) != "sent waits" {
				t.Fatalf("The start %d opens with %q, and the message is %q.", i, start.GetGoal(), f.state(item))
			}
		}
		f.started()
		if state := f.state(item); state != "steered" {
			t.Fatalf("With the start the message is %q.", state)
		}
	})
}

// A crash that LGTM Studio does not repair leaves the owner's message in the queue, and the owner's Resume
// delivers it. The server gives a message up only when the program crashed with it as often as one message is
// sent, or when the agent was stopped, and the thread says which one it was.
func TestMessageOfAnEndedProgramWaitsOrSaysWhyNot(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		end := func(reason linkv1.AgentReportReason) {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, f.agent.machine, f.agent.ended(f.agent.run, reason))
			})
		}
		resume := func() *linkv1.StartAgent {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.resumeAgent(ctx, tx, f.agent.agent, "")
				return err
			})
			return f.next()
		}
		givenUp := func(item int64, want webv1.MessageUndeliveredReason) {
			t.Helper()
			if state := f.state(item); state != "not_delivered" {
				t.Fatalf("The message is %q.", state)
			}
			f.do(func(ctx context.Context, tx *store.Tx) error {
				shown, err := scanDetailedThreadItem(tx.QueryRow(ctx, "SELECT "+detailedThreadItemColumns+" FROM thread_items WHERE agent_id = $1 AND number = $2", f.agent.agent, item))
				if err == nil && shown.GetUndeliveredReason() != want {
					t.Errorf("The thread names the reason %v, want %v.", shown.GetUndeliveredReason(), want)
				}
				return err
			})
		}
		const crashed = linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED
		item := f.say("Also close the task.")
		end(crashed)
		if state := f.state(item); state != "sent waits" {
			t.Fatalf("After the crash the message is %q.", state)
		}
		start := resume()
		if start.GetGoal() != carryOnMessage+"\n\n"+repeatLine+"\nAlso close the task." {
			t.Fatalf("The owner's Resume opens with %q.", start.GetGoal())
		}
		f.started()
		f.delivered(start.GetOpeningTurn(), beganTurn)
		if state := f.state(item); state != "steered" {
			t.Fatalf("With the start the message is %q.", state)
		}

		item = f.say("Try it once more.")
		f.do(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agent_waiting_messages SET dispatched = true, sends = $3 WHERE agent_id = $1 AND item = $2", f.agent.agent, item, messageSendLimit)
			return err
		})
		end(crashed)
		givenUp(item, undeliveredSendLimit)

		if start = resume(); start.GetGoal() != carryOnMessage {
			t.Fatalf("The Resume after the last crash opens with %q.", start.GetGoal())
		}
		f.started()
		f.delivered(start.GetOpeningTurn(), beganTurn)
		item = f.say("One more thing.")
		f.do(func(ctx context.Context, tx *store.Tx) error {
			return f.service.finishLeadState(ctx, tx, f.agent.agent, "stopped", "", false, false, int64(start.GetOpeningTurn()), webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
		})
		givenUp(item, undeliveredStopped)
	})
}

// The owner can write the words that LGTM Studio opened the agent with, and the same words twice. A start that
// never ran keeps each of these messages for the next one.
func TestRepeatedInstructionOutlivesAStartThatNeverRan(t *testing.T) {
	t.Parallel()
	queueFixtures(t, func(t *testing.T, f *queueFixture) {
		words := queued[string](f, `
SELECT coalesce(a.chat_opening, a.task, p.goal) FROM agents a LEFT JOIN projects p ON p.id = a.project_id WHERE a.id = $1`, f.agent.agent)
		fail := func() {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, f.agent.machine, &linkv1.AgentStartFailed{
					AgentId: f.agent.agent, StartId: f.agent.start, RunId: recordsID(t), Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED})
			})
		}
		resume := func(text string) *linkv1.StartAgent {
			t.Helper()
			f.do(func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.resumeAgent(ctx, tx, f.agent.agent, text)
				return err
			})
			return f.next()
		}
		f.restart(true)
		fail()
		first := resume(words).GetOpeningTurn()
		fail()
		second := resume(words)
		if want := words + "\n\n" + words; second.GetGoal() != want {
			t.Fatalf("The second start opens with %q.", second.GetGoal())
		}
		fail()
		start := resume("Next instruction.")
		if want := repeatLine + "\n" + words + "\n\n" + words + "\n\nNext instruction."; start.GetGoal() != want {
			t.Fatalf("The third start opens with %q.", start.GetGoal())
		}
		fail()
		if start = resume(""); start.GetGoal() != repeatLine+"\n"+words+"\n\n"+repeatLine+"\n"+words+"\n\nNext instruction." {
			t.Fatalf("The start without a new message opens with %q.", start.GetGoal())
		}
		f.started()
		f.delivered(start.GetOpeningTurn(), beganTurn)
		for _, item := range []uint64{first, second.GetOpeningTurn()} {
			if state := f.state(int64(item)); state != "steered" {
				t.Errorf("The instruction %d is %q.", item, state)
			}
		}
	})
}
