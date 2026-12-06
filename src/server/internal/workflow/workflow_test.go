package workflow_test

import (
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The shipped file holds the phases, moves, steps and settings of the build loop. TestShippedGates
// checks its gates.
func TestShippedBuildLoop(t *testing.T) {
	shipped := workflow.Shipped()
	w := shipped.Workflow
	if shipped.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || shipped.File != "" {
		t.Fatalf("The shipped workflow names the source %v and the file %q.", shipped.Source, shipped.File)
	}
	if len(shipped.Body) == 0 || len(shipped.Body) > workflow.MaxFileBytes || sha256.Sum256(shipped.Body) != shipped.SHA256 {
		t.Fatal("The shipped workflow's bytes or SHA-256 are wrong.")
	}
	if _, err := workflow.Parse(shipped.Body); err != nil {
		t.Fatalf("The shipped file is not valid: %v", err)
	}

	type phase struct {
		id, name string
		scope    webv1.PhaseScope
		lane     webv1.SprintLane
		first    bool
	}
	const (
		project = webv1.PhaseScope_PHASE_SCOPE_PROJECT
		sprint  = webv1.PhaseScope_PHASE_SCOPE_SPRINT
	)
	want := []phase{
		{"define", "1 Define", project, webv1.SprintLane_SPRINT_LANE_PLANNED, true},
		{"design", "2 Design and teams", project, webv1.SprintLane_SPRINT_LANE_PLANNED, false},
		{"running", "8 Keep running", project, webv1.SprintLane_SPRINT_LANE_DONE, false},
		{"plan", "3 Plan", sprint, webv1.SprintLane_SPRINT_LANE_PLANNED, true},
		{"build", "4 Build", sprint, webv1.SprintLane_SPRINT_LANE_IN_PROGRESS, false},
		{"verify", "5 Verify", sprint, webv1.SprintLane_SPRINT_LANE_IN_PROGRESS, false},
		{"review", "6 Review", sprint, webv1.SprintLane_SPRINT_LANE_REVIEW, false},
		{"handover", "7 Hand over", sprint, webv1.SprintLane_SPRINT_LANE_REVIEW, false},
		{"done", "Done", sprint, webv1.SprintLane_SPRINT_LANE_DONE, false},
	}
	var got []phase
	for _, p := range w.GetPhases() {
		got = append(got, phase{p.GetId(), p.GetName(), p.GetScope(), p.GetLane(), p.GetFirst()})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("The shipped phases are\n%v\nwant\n%v", got, want)
	}
	if workflow.FirstPhase(w, sprint).GetId() != "plan" || workflow.FirstPhase(w, project).GetId() != "define" {
		t.Fatal("The first phases of the shipped workflow are not 3 Plan and 1 Define.")
	}

	// The steps are the build loop's step lines, with the blocks of a phase.
	for id, lines := range map[string][]string{
		"define":   {"V0 exists -> Config file?: LGTM Studio looks for the file", "Build this? -> 2 Design and teams: yes"},
		"plan":     {"Teams started -> Plan read: Read the plan", "Block: Write each plan", "Block: Next round"},
		"build":    {"Plans agreed -> Tests on?", "Block: Build subitems", "Block: Build without tests", "Block: Fix team"},
		"verify":   {"Failure report written -> 4 Build: fix team"},
		"review":   {"All closed? -> Slices reviewed: no: fix, re-verify"},
		"handover": {"Approve release? -> Deployed: yes: approve deploy [OWNER]"},
		"running":  {"Failures explained -> Lessons in skills: Write lessons into skills, grades into the model ledger"},
	} {
		steps := strings.Split(workflow.Phase(w, id).GetSteps(), "\n")
		for _, line := range lines {
			if !slices.Contains(steps, line) {
				t.Errorf("The steps of %q lack the line %q.", id, line)
			}
		}
	}

	// The end result is agreed before the mockups are made (issue 1545, the owner's decision of
	// 2026-11-20, confirmed on 2026-12-05). 1 Define writes and reads the end-result page and makes
	// no mockups. The agreement moves the project into 2 Design and teams, which makes the mockups
	// first.
	define, design := workflow.Phase(w, "define").GetSteps(), strings.Split(workflow.Phase(w, "design").GetSteps(), "\n")
	if strings.Contains(strings.ToLower(define), "mockup") {
		t.Errorf("1 Define makes mockups before the end result is agreed:\n%s", define)
	}
	for _, line := range []string{"Change described -> End-result page written: Write the page (HTML)", "End-result page written -> Page read: Read the page [OWNER]"} {
		if !strings.Contains(define, line+"\n") {
			t.Errorf("The steps of 1 Define lack the line %q.", line)
		}
	}
	if len(design) < 3 || design[0] != "Change approved -> Mockups made if screens change: Make mockups from the agreed page" ||
		design[1] != "Mockups made if screens change -> Mockups read: Open mockups [OWNER]" || design[2] != "Mockups read -> Tests on?" {
		t.Errorf("2 Design and teams does not begin with the mockups of the agreed end result:\n%v", design)
	}

	type move struct {
		from, to string
		by       webv1.MoveActor
	}
	const (
		lead  = webv1.MoveActor_MOVE_ACTOR_LEAD
		owner = webv1.MoveActor_MOVE_ACTOR_OWNER
	)
	var moves []move
	for _, m := range w.GetMoves() {
		moves = append(moves, move{m.GetFromPhaseId(), m.GetToPhaseId(), m.GetBy()})
	}
	for _, m := range []move{
		{"define", "design", owner},
		{"plan", "build", lead}, {"build", "verify", lead}, {"verify", "review", lead},
		{"review", "handover", lead}, {"handover", "done", owner}, {"handover", "done", lead},
		{"build", "plan", lead}, {"verify", "build", lead}, {"review", "verify", lead}, {"review", "plan", lead},
		{"handover", "build", owner}, {"design", "define", owner}, {"running", "define", owner},
	} {
		if !slices.Contains(moves, m) {
			t.Errorf("The shipped workflow lacks the move %v.", m)
		}
	}
	if len(workflow.Moves(w, "handover", "done")) != 2 {
		t.Error("7 Hand over to Done is not a move of the owner and a move of the lead.")
	}

	wantSettings := &webv1.WorkflowSettings{
		Tests: true, AgentReview: true, PlanReview: true,
		ReviewVendor: webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED,
		TestsFirst:   true, LeadCapPoints: 0,
		StuckPoints: 12, StuckSharePercent: 30, StuckRounds: 3,
		FullRounds: 3, ApprovalFromRound: 5,
	}
	if !proto.Equal(w.GetSettings(), wantSettings) {
		t.Fatalf("The shipped settings are %v, want %v.", w.GetSettings(), wantSettings)
	}
}

// Each rule of a valid file refuses a file that breaks it, with a sentence for the owner.
func TestInvalidFiles(t *testing.T) {
	base := workflow.Shipped().Workflow
	encode := func(w *webv1.Workflow) []byte {
		data, err := protojson.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if _, err := workflow.Parse(encode(base)); err != nil {
		t.Fatalf("The shipped workflow, encoded again, is not valid: %v", err)
	}
	phase := func(w *webv1.Workflow, id string) *webv1.WorkflowPhase { return workflow.Phase(w, id) }
	cases := map[string]func(w *webv1.Workflow){
		"another version":           func(w *webv1.Workflow) { w.Version = 2 },
		"a blank name":              func(w *webv1.Workflow) { w.Name = " " },
		"no phases":                 func(w *webv1.Workflow) { w.Phases, w.Moves = nil, nil },
		"a repeated phase":          func(w *webv1.Workflow) { phase(w, "verify").Id = "build" },
		"an identifier with spaces": func(w *webv1.Workflow) { phase(w, "done").Id = "all done" },
		"a long identifier":         func(w *webv1.Workflow) { phase(w, "done").Id = strings.Repeat("d", 65) },
		"a phase without a scope":   func(w *webv1.Workflow) { phase(w, "done").Scope = 0 },
		"a scope out of range":      func(w *webv1.Workflow) { phase(w, "done").Scope = 7 },
		"a phase without a lane":    func(w *webv1.Workflow) { phase(w, "done").Lane = 0 },
		"a name with a line break":  func(w *webv1.Workflow) { phase(w, "done").Name = "Done\nnow" },
		"steps that are too long":   func(w *webv1.Workflow) { phase(w, "build").Steps = strings.Repeat("s", workflow.MaxStepsBytes+1) },
		"two first sprint phases":   func(w *webv1.Workflow) { phase(w, "build").First = true },
		"no first sprint phase":     func(w *webv1.Workflow) { phase(w, "plan").First = false },
		"no first project phase":    func(w *webv1.Workflow) { phase(w, "define").First = false },
		"no sprint phase": func(w *webv1.Workflow) {
			for _, p := range w.Phases {
				p.Scope = webv1.PhaseScope_PHASE_SCOPE_PROJECT
				p.First = p.Id == "define"
			}
		},
		"a move to an unknown phase": func(w *webv1.Workflow) { w.Moves[0].ToPhaseId = "nowhere" },
		"a move to the same phase":   func(w *webv1.Workflow) { w.Moves[0].ToPhaseId = w.Moves[0].FromPhaseId },
		"a move between scopes":      func(w *webv1.Workflow) { w.Moves[0].ToPhaseId = "plan" },
		"a move without an actor":    func(w *webv1.Workflow) { w.Moves[0].By = 0 },
		"a gate the server lacks":    func(w *webv1.Workflow) { w.Moves[0].Gate = "tests_green" },
		"a move without a label":     func(w *webv1.Workflow) { w.Moves[0].Label = "" },
		"a repeated move":            func(w *webv1.Workflow) { w.Moves = append(w.Moves, proto.CloneOf(w.Moves[0])) },
		"no settings":                func(w *webv1.Workflow) { w.Settings = nil },
		"no rule of a reviewer":      func(w *webv1.Workflow) { w.Settings.ReviewVendor = 0 },
		"a share over 100 percent":   func(w *webv1.Workflow) { w.Settings.StuckSharePercent = 101 },
		"a vendor rule out of range": func(w *webv1.Workflow) { w.Settings.ReviewVendor = 9 },
	}
	for name, mutate := range cases {
		w := proto.CloneOf(base)
		mutate(w)
		_, err := workflow.Parse(encode(w))
		if err == nil {
			t.Errorf("A file with %s was accepted.", name)
			continue
		}
		if reason := err.Error(); reason == "" || !strings.HasSuffix(reason, ".") || strings.Contains(reason, "\n") {
			t.Errorf("A file with %s was refused without one sentence: %q", name, reason)
		}
	}

	for name, data := range map[string][]byte{
		"an unknown field":      []byte(`{"version":1,"name":"x","colour":"red"}`),
		"a repeated field":      []byte(`{"version":1,"version":1}`),
		"text that is not JSON": []byte("version: 1"),
		"a NUL byte":            append(encode(base), 0),
		"too many bytes":        append(encode(base), []byte(strings.Repeat(" ", workflow.MaxFileBytes))...),
	} {
		if _, err := workflow.Parse(data); err == nil {
			t.Errorf("A file with %s was accepted.", name)
		}
	}

	// The proto names and the JSON names of the contract both read, so the owner may copy either.
	camel, err := protojson.MarshalOptions{UseProtoNames: false}.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := workflow.Parse(camel); err != nil || !proto.Equal(got, base) {
		t.Fatalf("A file with the JSON names of the contract did not read back (%v).", err)
	}
}

// Issues 1890 and 1891: the steps of 3 Plan follow the review settings of the same file. They
// name no round number, because full_rounds and approval_from_round hold those, and a workflow
// file with other settings stays true. A round fixes its blockers and majors in the plan, and a
// minor goes into the builder's task as a note.
func TestShippedPlanStepsFollowTheSettings(t *testing.T) {
	steps := workflow.Phase(workflow.Shipped().Workflow, "plan").GetSteps()
	if found := regexp.MustCompile(`(?i)round \d`).FindAllString(steps, -1); len(found) > 0 {
		t.Errorf("The steps of 3 Plan name round numbers %q, which the review settings hold.", found)
	}
	if strings.Contains(steps, "Fold everything") {
		t.Error("The steps of 3 Plan still fold every finding of a round, minors included.")
	}
	lines := strings.Split(steps, "\n")
	for _, line := range []string{
		"Report not clean -> Blockers, majors fixed: Fix blockers and majors in the plan; put each minor into its builder's task as a note",
		"Blockers, majors fixed -> Full rounds done?: Script counts",
		"Full rounds done? -> Full review: no",
		"Full rounds done? -> Approval round?: yes",
		"Approval round? -> Blockers, majors review: no",
		"Approval round? -> Approve next round?: yes: ping the owner, says why [OWNER]",
	} {
		if !slices.Contains(lines, line) {
			t.Errorf("The steps of 3 Plan lack the line %q.", line)
		}
	}
}
