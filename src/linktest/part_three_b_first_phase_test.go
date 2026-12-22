package linktest

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Issue 1894. A new project enters 1 Define, the first project phase of the shipped build loop,
// in the write that creates it. WatchProjectStages, which the Status view reads, shows the phase
// before the lead writes anything, and the lead hears the steps of 1 Define after its goal in the
// one input of its first turn. The lead's turn only answers, so no later write makes the phase.
//
// The case starts a server, a client and a lead; it waits for no limit of the product.
func TestPartThreeBNewProjectEntersDefine(t *testing.T) {
	t.Parallel()
	const goal = "part three b first phase goal"
	f := newPartThreeBFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{sevenText("the lead read its goal")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, goal)
	f.log.wait(t, sprintSixWait, "the lead to answer its goal", lead, sprintFiveIdle)

	if stage := f.stage(t, project); stage.GetPhaseId() != "define" || len(stage.GetOutputs()) != 0 ||
		stage.GetEndResult().GetRevision() != 0 {
		t.Fatalf("WatchProjectStages shows %v for the new project, want 1 Define without outputs or an end result.", stage)
	}
	prompts := f.prompts(t, leadStart)
	if len(prompts) != 1 {
		t.Fatalf("The lead received %d inputs, want its first prompt only.", len(prompts))
	}
	requireFirstPhaseSteps(t, prompts[0], goal, "1 Define", f.shippedSteps(t, project, "define"))
}
