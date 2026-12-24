package agents

import (
	"testing"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Every command that a keeper runs names its start for the link, which writes it into the
// command's receipt. Review runner-link-app, finding M1.
func TestKeptCommandStartNamesEveryKeptCommand(t *testing.T) {
	t.Parallel()
	const agent, start = "agent-kept", "start-kept"
	kept := map[string]*linkv1.Command{
		"Prompt":     {Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{AgentId: agent, StartId: start, Turn: 2}}},
		"Steer":      {Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{AgentId: agent, StartId: start}}},
		"CancelTurn": {Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{AgentId: agent, StartId: start, Turn: 2}}},
		"StopAgent":  {Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: agent, StartId: start}}},
		"AnswerRequest": {Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
			AgentId: agent, StartId: start, Request: 3, Answer: &linkv1.AnswerRequest_Choice{Choice: 1},
		}}},
	}
	for name, cmd := range kept {
		if !validKeptCommand(cmd) {
			t.Fatalf("the fixture %s is not a command that a keeper runs", name)
		}
		if got := KeptCommandStart(cmd); got != start {
			t.Errorf("the start of %s was %q, want %q", name, got, start)
		}
	}
	// A start of an agent makes a new start, and a command of the machine names none.
	for name, cmd := range map[string]*linkv1.Command{
		"StartAgent":     {Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{AgentId: agent}}},
		"ScanHarnesses":  {Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}}},
		"invalid Prompt": {Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{AgentId: agent, StartId: start}}},
		"no action":      {},
	} {
		if got := KeptCommandStart(cmd); got != "" {
			t.Errorf("%s named the start %q", name, got)
		}
	}
}

// keptRunner returns an agent supervisor with one lead whose keeper, when the runner attached, named the
// commands it took.
func keptRunner(t *testing.T, agent, start string, taken ...*keeperv1.TakenCommand) (*Runner, *keeperLink) {
	t.Helper()
	link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{AgentId: agent, StartId: start, Commands: taken}, 0)
	l := newLead(agent, start, "run-kept")
	l.keeper, l.kept = link, true
	return &Runner{opts: Options{Keepers: true}, ctx: t.Context(), leads: map[string]*lead{start: l}}, link
}

// pushedCommands returns the identifiers of the commands that the runner queued for its keeper.
func pushedCommands(link *keeperLink) []string {
	link.conn.mu.Lock()
	defer link.conn.mu.Unlock()
	var ids []string
	for _, frame := range link.conn.queue {
		if command := frame.GetAgentCommand(); command != nil {
			ids = append(ids, command.GetCommandId())
		}
	}
	return ids
}

// A command past its expiry that the keeper took before the runner restarted is handed to the
// keeper, which answers with its own outcome. One that the keeper never took is answered expired
// and never reaches it. Review runner-link-app, finding M2.
func TestKeptCommandPastItsExpiryIsAnsweredByItsKeeper(t *testing.T) {
	t.Parallel()
	const agent, start = "agent-kept", "start-kept"
	expired := func() bool { return false }
	prompt := func(id string) *linkv1.Command {
		return &linkv1.Command{Id: id, Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: agent, StartId: start, Turn: 2, Text: "Check the result.",
		}}}
	}

	t.Run("taken and running", func(t *testing.T) {
		t.Parallel()
		r, link := keptRunner(t, agent, start, &keeperv1.TakenCommand{CommandId: "taken"})
		run, ok := r.admitKept(prompt("taken"), expired)
		if !ok {
			t.Fatal("the command of a kept start took the path of a start without a keeper")
		}
		if ids := pushedCommands(link); len(ids) != 1 || ids[0] != "taken" {
			t.Fatalf("the runner queued %v for the keeper, want the taken command", ids)
		}
		link.settle(&keeperv1.CommandDone{CommandId: "taken", Outcome: actionDone})
		if outcome, err := run(t.Context()); outcome != actionDone || err != nil {
			t.Fatalf("the taken command was answered %s, %v, want the keeper's done", outcome, err)
		}
	})

	t.Run("taken and finished", func(t *testing.T) {
		t.Parallel()
		done := actionDone
		r, _ := keptRunner(t, agent, start, &keeperv1.TakenCommand{CommandId: "finished", Outcome: &done})
		run, ok := r.admitKept(prompt("finished"), expired)
		if !ok {
			t.Fatal("the command of a kept start took the path of a start without a keeper")
		}
		if outcome, err := run(t.Context()); outcome != actionDone || err != nil {
			t.Fatalf("the finished command was answered %s, %v, want the keeper's done", outcome, err)
		}
	})

	t.Run("never taken", func(t *testing.T) {
		t.Parallel()
		r, link := keptRunner(t, agent, start, &keeperv1.TakenCommand{CommandId: "taken"})
		run, ok := r.admitKept(prompt("fresh"), expired)
		if !ok {
			t.Fatal("the command of a kept start took the path of a start without a keeper")
		}
		if outcome, err := run(t.Context()); outcome != actionExpired || err != nil {
			t.Fatalf("an expired command that the keeper never took was answered %s, %v", outcome, err)
		}
		if ids := pushedCommands(link); len(ids) != 0 {
			t.Fatalf("the runner handed %v to the keeper after its expiry", ids)
		}
	})
}
