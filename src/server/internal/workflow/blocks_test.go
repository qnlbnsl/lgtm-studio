package workflow_test

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// withBlocks returns the shipped workflow with two blocks in 4 Build and a move from one of them
// into a block of 5 Verify.
func withBlocks(t *testing.T) *webv1.Workflow {
	t.Helper()
	w := proto.CloneOf(workflow.Shipped().Workflow)
	build := workflow.Phase(w, "build")
	build.Steps = "Plans agreed -> Subitems assigned: Assign up to its cap"
	build.Blocks = []*webv1.WorkflowBlock{
		{Id: "write-tests", Name: "Write tests", Role: webv1.AgentRole_AGENT_ROLE_TEST_WRITER, Steps: "Write the tests from the plan.\nRun them; each fails on its assertion."},
		{Id: "write-code", Name: "Write code", Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Steps: "Write the code until the tests pass."},
	}
	workflow.Phase(w, "verify").Blocks = []*webv1.WorkflowBlock{
		{Id: "check-evidence", Name: "Check evidence", Role: webv1.AgentRole_AGENT_ROLE_REVIEWER},
	}
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() == "build" && move.GetToPhaseId() == "verify" {
			move.FromBlockId, move.ToBlockId = "write-code", "check-evidence"
		}
	}
	return w
}

// A phase without blocks is one block: its own steps, done by its lead. A phase with blocks has
// them in their order.
func TestBlocksOfAPhase(t *testing.T) {
	t.Parallel()
	shipped := workflow.Shipped().Workflow
	for _, c := range []struct {
		phase string
		role  webv1.AgentRole
	}{
		{"define", webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD},
		{"build", webv1.AgentRole_AGENT_ROLE_TEAM_LEAD},
	} {
		phase := workflow.Phase(shipped, c.phase)
		blocks := workflow.Blocks(phase)
		if len(blocks) != 1 {
			t.Fatalf("The phase %q without blocks has %d blocks, want 1.", c.phase, len(blocks))
		}
		b := blocks[0]
		if b.GetId() != phase.GetId() || b.GetName() != phase.GetName() || b.GetRole() != c.role || b.GetSteps() != phase.GetSteps() {
			t.Errorf("The one block of %q is %v, want the phase's identifier, name and steps with the role %v.", c.phase, b, c.role)
		}
		if len(phase.GetBlocks()) != 0 {
			t.Errorf("Blocks changed the phase %q.", c.phase)
		}
	}

	w := withBlocks(t)
	blocks := workflow.Blocks(workflow.Phase(w, "build"))
	if len(blocks) != 2 || blocks[0].GetId() != "write-tests" || blocks[1].GetId() != "write-code" {
		t.Errorf("The blocks of 4 Build are %v, want write-tests then write-code.", blocks)
	}
	if workflow.Blocks(nil) != nil {
		t.Error("A missing phase has blocks.")
	}
}

// A workflow file with blocks is read, and its blocks keep their roles and steps.
func TestParseBlocks(t *testing.T) {
	t.Parallel()
	body, err := workflow.Marshal(withBlocks(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"AGENT_ROLE_TEST_WRITER"`) {
		t.Fatalf("The file names no role:\n%.400s", body)
	}
	parsed, err := workflow.Parse(body)
	if err != nil {
		t.Fatalf("A valid workflow with blocks is refused: %v", err)
	}
	if !proto.Equal(parsed, withBlocks(t)) {
		t.Error("The parsed workflow differs from the written one.")
	}
}

// Each rule of a block and of a move between blocks has its problem, naming its place.
func TestBlockProblems(t *testing.T) {
	t.Parallel()
	if problems := workflow.Problems(withBlocks(t)); len(problems) != 0 {
		t.Fatalf("A valid workflow with blocks has problems: %q", problems)
	}
	for _, c := range []struct {
		name   string
		change func(w *webv1.Workflow)
		want   string
	}{
		{"identifier", func(w *webv1.Workflow) { workflow.Phase(w, "build").Blocks[0].Id = "Write Tests" },
			`Block 1 of the phase "build" has an identifier that is not valid.`},
		{"repeated identifier", func(w *webv1.Workflow) { workflow.Phase(w, "verify").Blocks[0].Id = "write-code" },
			`Block 1 of the phase "verify" repeats the identifier "write-code".`},
		{"name", func(w *webv1.Workflow) { workflow.Phase(w, "build").Blocks[1].Name = " " },
			`The block "write-code" has a name that is missing or not valid.`},
		{"no role", func(w *webv1.Workflow) {
			workflow.Phase(w, "build").Blocks[1].Role = webv1.AgentRole_AGENT_ROLE_UNSPECIFIED
		}, `The block "write-code" names no role that does work of a project.`},
		{"repository agent", func(w *webv1.Workflow) {
			workflow.Phase(w, "build").Blocks[1].Role = webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT
		}, `The block "write-code" names no role that does work of a project.`},
		{"control character", func(w *webv1.Workflow) { workflow.Phase(w, "build").Blocks[0].Steps = "a\x01b" },
			`The steps of the block "write-tests" are not valid text.`},
		{"steps together", func(w *webv1.Workflow) {
			workflow.Phase(w, "build").Blocks[1].Steps = strings.Repeat("s", workflow.MaxStepsBytes)
		}, `The steps of the phase "build" and its blocks are longer than 24576 bytes together.`},
		{"too many blocks", func(w *webv1.Workflow) {
			build := workflow.Phase(w, "build")
			for i := range 31 {
				build.Blocks = append(build.Blocks, &webv1.WorkflowBlock{
					Id: "extra-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Name: "Extra", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
				})
			}
		}, `The phase "build" has more than 32 blocks.`},
		{"block of another phase", func(w *webv1.Workflow) {
			for _, move := range w.GetMoves() {
				if move.GetFromBlockId() == "write-code" {
					move.FromBlockId = "check-evidence"
				}
			}
		}, "names a block that its phase does not have."},
		{"unknown block", func(w *webv1.Workflow) {
			for _, move := range w.GetMoves() {
				if move.GetToBlockId() == "check-evidence" {
					move.ToBlockId = "missing"
				}
			}
		}, "names a block that its phase does not have."},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := withBlocks(t)
			c.change(w)
			problems := workflow.Problems(w)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasSuffix(p, c.want) }) {
				t.Errorf("The problems are %q, want one that ends with %q.", problems, c.want)
			}
			if err := workflow.Check(w); err == nil {
				t.Error("Check accepts the workflow.")
			}
		})
	}
}

// The lead of a phase with blocks receives each block with its role and steps, in order, after the
// phase's own steps. A move from a block names its blocks.
func TestStepsMessageRunsBlocks(t *testing.T) {
	t.Parallel()
	text := workflow.StepsMessage(withBlocks(t), "build", "Sprint 1 entered 4 Build.")
	order := []string{
		"Sprint 1 entered 4 Build.",
		"The steps of 4 Build:\nPlans agreed -> Subitems assigned: Assign up to its cap",
		"4 Build runs in 2 blocks, in this order.",
		"Block 1, Write tests, is done by a test writer. Its steps:\nWrite the tests from the plan.\nRun them; each fails on its assertion.",
		"Block 2, Write code, is done by a builder. Its steps:\nWrite the code until the tests pass.",
		"The settings: ",
		"- From the block Write code to 5 Verify, block Check evidence, by the lead (All teams merged)",
	}
	at := 0
	for _, want := range order {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("The message lacks %q after byte %d:\n%s", want, at, text)
		}
		at += i + len(want)
	}

	verify := workflow.StepsMessage(withBlocks(t), "verify", "Sprint 1 entered 5 Verify.")
	if !strings.Contains(verify, "Block 1, Check evidence, is done by a reviewer. It has no steps.") {
		t.Errorf("The message of a block without steps is:\n%s", verify)
	}

	// A phase without blocks keeps the message it had: no word of blocks.
	plain := workflow.StepsMessage(workflow.Shipped().Workflow, "build", "Sprint 1 entered 4 Build.")
	if strings.Contains(plain, "runs in") || strings.Contains(plain, "From the block") {
		t.Errorf("The message of a phase without blocks speaks of blocks:\n%s", plain)
	}
}
