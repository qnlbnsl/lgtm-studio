package workflow_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The shipped build loop sets the gates of sprint B, and its moves back need no gate.
func TestShippedGates(t *testing.T) {
	t.Parallel()
	w := workflow.Shipped().Workflow
	type move struct {
		from, to string
		by       webv1.MoveActor
	}
	const (
		lead  = webv1.MoveActor_MOVE_ACTOR_LEAD
		owner = webv1.MoveActor_MOVE_ACTOR_OWNER
	)
	want := map[move]string{
		{"define", "design", owner}:  workflow.GateEndResultAgreed,
		{"build", "verify", lead}:    workflow.GateTasksDone,
		{"review", "handover", lead}: workflow.GateReviewClosed,
		{"handover", "done", owner}:  "",
		{"handover", "done", lead}:   workflow.GateFixUsersCannotSee,
		{"build", "plan", lead}:      "",
		{"verify", "build", lead}:    "",
		{"review", "verify", lead}:   "",
		{"review", "plan", lead}:     "",
		{"handover", "build", owner}: "",
		{"design", "define", owner}:  "",
		{"plan", "build", lead}:      "",
		{"verify", "review", lead}:   "",
		{"running", "define", owner}: "",
		{"design", "running", lead}:  "",
		{"running", "design", lead}:  "",
	}
	got := map[move]string{}
	for _, m := range w.GetMoves() {
		got[move{m.GetFromPhaseId(), m.GetToPhaseId(), m.GetBy()}] = m.GetGate()
	}
	for m, gate := range want {
		if g, ok := got[m]; !ok || g != gate {
			t.Errorf("The shipped move %v has the gate %q (present %t), want %q.", m, g, ok, gate)
		}
	}
}

// A file names only the gate words that the server knows, each on a move of its own scope.
func TestGateWordsOfAFile(t *testing.T) {
	t.Parallel()
	base := workflow.Shipped().Workflow
	moveOf := func(w *webv1.Workflow, from, to string, by webv1.MoveActor) *webv1.WorkflowMove {
		for _, m := range w.GetMoves() {
			if m.GetFromPhaseId() == from && m.GetToPhaseId() == to && m.GetBy() == by {
				return m
			}
		}
		t.Fatalf("The shipped workflow lacks the move %s to %s.", from, to)
		return nil
	}
	cases := map[string]func(w *webv1.Workflow){
		"an unknown word": func(w *webv1.Workflow) {
			moveOf(w, "plan", "build", webv1.MoveActor_MOVE_ACTOR_LEAD).Gate = "tests_green"
		},
		"a project gate on a sprint move": func(w *webv1.Workflow) {
			moveOf(w, "plan", "build", webv1.MoveActor_MOVE_ACTOR_LEAD).Gate = workflow.GateEndResultAgreed
		},
		"a sprint gate on a project move": func(w *webv1.Workflow) {
			moveOf(w, "design", "running", webv1.MoveActor_MOVE_ACTOR_LEAD).Gate = workflow.GateTasksDone
		},
	}
	for name, mutate := range cases {
		w := proto.CloneOf(base)
		mutate(w)
		data, err := protojson.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := workflow.Parse(data); err == nil || !strings.HasSuffix(err.Error(), ".") {
			t.Errorf("A file with %s returned %v, want a refusal of one sentence.", name, err)
		}
	}
	// Every gate word may stand on a move of its own scope.
	w := proto.CloneOf(base)
	moveOf(w, "plan", "build", webv1.MoveActor_MOVE_ACTOR_LEAD).Gate = workflow.GateReviewClosed
	moveOf(w, "running", "define", webv1.MoveActor_MOVE_ACTOR_OWNER).Gate = workflow.GateEndResultAgreed
	if err := workflow.Check(w); err != nil {
		t.Errorf("A file with gates on moves of their own scope was refused: %v", err)
	}
}

// Each gate is met by its own condition, and the server's sentence says which condition holds.
func TestEvaluateGates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		gate  string
		facts workflow.Facts
		met   bool
	}{
		{"no gate", "", workflow.Facts{OpenTasks: 3}, true},
		{"end result agreed", workflow.GateEndResultAgreed, workflow.Facts{EndResultAgreed: true}, true},
		{"end result draft", workflow.GateEndResultAgreed, workflow.Facts{}, false},
		{"tasks done", workflow.GateTasksDone, workflow.Facts{}, true},
		{"a task open", workflow.GateTasksDone, workflow.Facts{OpenTasks: 1}, false},
		{"two tasks still open", workflow.GateReviewClosed, workflow.Facts{OpenTasks: 2}, false},
		{"a task in review", workflow.GateReviewClosed, workflow.Facts{TasksInReview: 1, OpenTasks: 1}, false},
		{"fix stated", workflow.GateFixUsersCannotSee, workflow.Facts{Fix: true, UsersCannotSee: true}, true},
		{"fix not stated", workflow.GateFixUsersCannotSee, workflow.Facts{Fix: true}, false},
		{"not a fix sprint", workflow.GateFixUsersCannotSee, workflow.Facts{UsersCannotSee: true}, false},
		{"an unknown word", "tests_green", workflow.Facts{}, false},
	}
	for _, c := range cases {
		met, sentence := workflow.Evaluate(c.gate, c.facts)
		if met != c.met {
			t.Errorf("%s: met is %t, want %t.", c.name, met, c.met)
		}
		if c.gate != "" && (sentence == "" || !strings.HasSuffix(sentence, ".") || strings.Contains(sentence, "\n")) {
			t.Errorf("%s: the sentence %q is not one sentence.", c.name, sentence)
		}
	}
	if _, sentence := workflow.Evaluate(workflow.GateTasksDone, workflow.Facts{OpenTasks: 2}); !strings.Contains(sentence, "2 tasks") {
		t.Errorf("The sentence of two open tasks is %q, want the count.", sentence)
	}
}

// The message of a phase holds the phase's name, its steps, the settings, and the moves out of the
// phase with their gates, within 32 kibibytes.
func TestStepsMessage(t *testing.T) {
	t.Parallel()
	w := workflow.Shipped().Workflow
	text := workflow.StepsMessage(w, "build", "Sprint 1, Board, entered 4 Build.")
	lines := strings.Split(text, "\n")
	if lines[0] != "Sprint 1, Board, entered 4 Build." {
		t.Errorf("The message begins with %q.", lines[0])
	}
	for _, want := range []string{
		"Plans agreed -> Tests on?", "Block: Fix team", // the steps
		"Tests are on.", "A reviewer of another vendor is preferred.", // the settings
		"To 5 Verify, by the lead (All teams merged), when every task of the sprint is done or dropped.",
		"To 3 Plan, by the lead (Plan wrong).",
	} {
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.Contains(line, want) }) {
			t.Errorf("The message of 4 Build lacks %q:\n%s", want, text)
		}
	}
	// A lead has no cap of points since the owner's decision of 2026-12-06 (issue 1635).
	if regexp.MustCompile(`\bcap\b`).MatchString(text) {
		t.Errorf("The message of 4 Build still names a cap:\n%s", text)
	}
	if strings.Contains(text, "6 Review") || strings.Contains(text, "Verified ->") {
		t.Error("The message of 4 Build holds the steps or moves of another phase.")
	}

	// A workflow whose steps and moves are as long as a file allows still gives a message within
	// the limit of a message.
	long := proto.CloneOf(w)
	workflow.Phase(long, "build").Steps = strings.Repeat("ä", workflow.MaxStepsBytes/2)
	for i := range 200 {
		long.Moves = append(long.Moves, &webv1.WorkflowMove{
			FromPhaseId: "build", ToPhaseId: "verify", By: webv1.MoveActor_MOVE_ACTOR_OWNER,
			Label: strings.Repeat("m", 200) + string(rune('a'+i%26)),
		})
	}
	text = workflow.StepsMessage(long, "build", "Sprint 2 entered 4 Build.")
	if len(text) > workflow.MaxStepsMessageBytes || !strings.HasPrefix(text, "Sprint 2 entered 4 Build.") {
		t.Errorf("The long message has %d bytes, want at most %d.", len(text), workflow.MaxStepsMessageBytes)
	}
	if !utf8.ValidString(text) {
		t.Error("The cut message is not valid UTF-8.")
	}

	if text := workflow.StepsMessage(w, "done", "Sprint 1 entered Done."); !strings.Contains(text, "Done has no steps.") {
		t.Errorf("The message of a phase without steps is %q.", text)
	}
}

func TestImportStepsDescribeCurrentDeliveryAndBaseline(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("shipped/repository-import.json")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflow.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"define", "import", "delivery", "handover"} {
		steps := workflow.Phase(w, id).Steps
		if !strings.Contains(steps, "every selected part is verified and delivered") || !strings.Contains(steps, "owner chose End import") || strings.Contains(steps, "Only when the owner explicitly says") {
			t.Errorf("%s gives the wrong conditions for finish_import", id)
		}
	}
	for _, id := range []string{"define", "import"} {
		steps := workflow.Phase(w, id).Steps
		message := workflow.StepsMessage(w, id, "Resume")
		if !strings.Contains(message, "preview_failure") || !strings.Contains(message, "pause the affected interface work and report its reason") {
			t.Fatalf("%s omits the preview failure instructions", id)
		}
		if !strings.Contains(message, steps) || !strings.Contains(steps, "finish_import") || !strings.Contains(steps, "session_report") || !strings.Contains(steps, "one baseline by the import lead") || !strings.Contains(steps, ".lgtm/studio.json") {
			t.Fatal(message)
		}
	}
	execute := workflow.Phase(w, "execute").Steps
	before, _, ok := strings.Cut(execute, "Divide the screen captures")
	if !ok || !strings.Contains(before, "record_mocks") || !strings.Contains(before, "read_design_record kind preview") ||
		!strings.Contains(before, "screen_id") || !strings.Contains(before, "clicks") || !strings.Contains(before, "second page is visible") {
		t.Error("The preview host team must test a saved link before distributing captures.")
	}
	steps := workflow.Phase(w, "import").Steps
	for _, tool := range []string{"record_ui_inventory", "capture_ui_page", "add_ui_flow", "check_ui_item", "decide_ui_region", "both themes", "record_design", "move_project", "finish_import"} {
		_, rest, found := strings.Cut(steps, tool)
		if !found {
			t.Fatalf("Import omits %s or places it out of order", tool)
		}
		steps = rest
	}
}
