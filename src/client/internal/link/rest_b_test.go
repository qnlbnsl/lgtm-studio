package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the link's part of sprint B of the design of 2026-12-02 about the rest of the website
// (s2-rest-B-C): the agent limit of the machine's standing reaches the runner, and a start's
// identity is checked.

func TestStandingCarriesTheAgentLimit(t *testing.T) {
	t.Parallel()
	h := newCommandHandler(nil, nil, nil, nil, nil)
	var applied []*uint32
	h.setRunnerCommands(runnerCommandOptions{agentLimit: func(limit *uint32) { applied = append(applied, limit) }})
	one := uint32(1)
	h.applyState(&linkv1.MachineState{Revision: 1, AgentLimit: &one})
	h.applyState(&linkv1.MachineState{Revision: 1, AgentLimit: &one})
	h.applyState(&linkv1.MachineState{Revision: 2})
	if len(applied) != 2 || applied[0] == nil || *applied[0] != 1 || applied[1] != nil {
		t.Fatalf("the runner received %v, want the limit 1 and then the machine's own", applied)
	}
}

func TestStartIdentityIsChecked(t *testing.T) {
	t.Parallel()
	start := sprint5StartCommand(1, 1, "/work/repository")
	start.GetStartAgent().GitIdentity = &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com"}
	start.GetStartAgent().RemoveCredits = true
	if kind, err := runnerCommandKind(start); err != nil || kind != runnerStart {
		t.Fatalf("a start with a valid identity: %v %v", kind, err)
	}
	start.GetStartAgent().GitIdentity = &linkv1.GitIdentity{Name: "Maya\nOkafor", Email: "maya@example.invalid"}
	if _, err := runnerCommandKind(start); err != ErrInvalidCommand {
		t.Fatalf("a start with a line break in its identity: %v", err)
	}
}
