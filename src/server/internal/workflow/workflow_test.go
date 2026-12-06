package workflow_test

import (
	"crypto/sha256"
	"encoding/json"
	"os"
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
	// From the approved page, a change with screens reaches the tests decision through the mockups
	// that the owner opens, and a change without screens reaches it without them (review M7). The
	// user-flow tests use mockups when they exist.
	steps := map[string][]labeledEdge{}
	for _, line := range design {
		edge, label, _ := strings.Cut(line, ": ")
		if from, to, ok := strings.Cut(edge, " -> "); ok {
			steps[from] = append(steps[from], labeledEdge{to, label})
		}
	}
	requireScreensBranches(t, "the shipped workflow", steps, "Change approved", "Screens change?", "Tests on?", "Mockups read",
		func(node string) bool { return strings.Contains(node, "Mockup") })
	gateEdges := []struct {
		from, to, sampleFrom, sampleTo, label string
	}{
		{"Screens change?", "Mockups made", "phase-2-screens", "phase-2-mockups", "yes: record screens_change true with write_end_result, then make mockups from the agreed page"},
		{"Mockups made", "Mockups read", "phase-2-mockups", "phase-2-mockups-read", "Open and approve the design [OWNER]"},
		{"Screens change?", "Tests on?", "phase-2-screens", "phase-2-state-2", "no: record screens_change false with write_end_result"},
	}
	for _, edge := range gateEdges {
		line := edge.from + " -> " + edge.to + ": " + edge.label
		if !slices.Contains(design, line) {
			t.Errorf("The steps of 2 Design and teams lack the line %q.", line)
		}
	}
	if !slices.Contains(design, "Tests on? -> User-flow tests written: yes: write from page, and from mockups when they exist") {
		t.Errorf("The user-flow tests of the shipped workflow do not use mockups only when they exist:\n%v", design)
	}
	sampleBody, err := os.ReadFile("../../../frontend/assets/build-loop.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Phases []struct {
			Blocks []struct{ ID, Name string }
		}
		Moves []struct{ From, To, When string }
	}
	if err := json.Unmarshal(sampleBody, &sample); err != nil {
		t.Fatal(err)
	}
	names, graph := map[string]string{}, map[string][]labeledEdge{}
	for _, phase := range sample.Phases {
		for _, block := range phase.Blocks {
			names[block.ID] = block.Name
		}
	}
	userFlows := false
	for _, m := range sample.Moves {
		graph[m.From] = append(graph[m.From], labeledEdge{m.To, m.When})
		userFlows = userFlows || m.When == "yes: write from page, and from mockups when they exist"
	}
	requireScreensBranches(t, "the sample workflow", graph, "phase-2-state-1", "phase-2-screens", "phase-2-state-2", "phase-2-mockups-read",
		func(node string) bool { return strings.Contains(names[node], "Mockup") })
	for _, edge := range gateEdges {
		if !slices.Contains(graph[edge.sampleFrom], labeledEdge{edge.sampleTo, edge.label}) {
			t.Errorf("The sample workflow lacks the move from %q to %q labeled %q.", edge.from, edge.to, edge.label)
		}
	}
	if !userFlows {
		t.Error("The user-flow tests of the sample workflow do not use mockups only when they exist.")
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
		TestsFirst:   true,
		StuckPoints:  12, StuckSharePercent: 30, StuckRounds: 3,
		FullRounds: 3, ApprovalFromRound: 5,
		MockupApprovalBeforePlanning: true,
	}
	if !proto.Equal(w.GetSettings(), wantSettings) {
		t.Fatalf("The shipped settings are %v, want %v.", w.GetSettings(), wantSettings)
	}
}

// Each rule of a valid file refuses a file that breaks it, with a sentence for the owner.
// Work is sized low, medium or high, and a lead has no cap of points (the owner's decision of
// 2026-12-06, issue 1635). The shipped design phase sizes so, and a workflow file that still sets
// a cap is not a workflow.
func TestSizedLowMediumOrHigh(t *testing.T) {
	w := workflow.Shipped().Workflow
	design := workflow.Phase(w, "design").GetSteps()
	for _, want := range []string{
		"Split by domain -> Sized low, medium or high: Size each unit low, medium or high; split what is high where it can be split",
		"Sized low, medium or high -> Teams decided",
	} {
		if !strings.Contains(design, want) {
			t.Errorf("The steps of 2 Design and teams lack %q.", want)
		}
	}
	// The sizing step carries what each size means, the rule for a doubt and the split of a high
	// unit (review finding 4), and the website's copy of the build loop says the same in the inner
	// moves of its state Sized low, medium or high.
	meanings := []string{
		"Low: One file or a mechanical change, such as a rename, a setting, a text or a small fix with a plain cause; its check is clear; no design choice",
		"Medium: A few files that follow an existing pattern; tests exist or are easy to add; the approach is known",
		"High: Many files or a boundary between parts, such as a server, a client and a website; an unknown cause; a new design; anything that touches money, sign-in, the deletion of data or concurrency",
		"When unsure, choose one level up",
		"Before you rate a unit high, try to split it into medium units with their own checks",
	}
	sizing := design[strings.Index(design, "-> Sized low, medium or high:"):strings.Index(design, "Sized low, medium or high -> Teams decided")]
	for _, want := range meanings {
		if !strings.Contains(sizing, "\n  "+want+".\n") {
			t.Errorf("The sizing step lacks the line %q.", want)
		}
	}
	data, err := os.ReadFile("../../../frontend/assets/build-loop.json")
	if err != nil {
		t.Fatal(err)
	}
	var website struct {
		Phases []struct {
			Blocks []struct {
				Name  string
				Steps []struct{ To, When string }
			}
		}
	}
	if err := json.Unmarshal(data, &website); err != nil {
		t.Fatal(err)
	}
	var inner []string
	for _, phase := range website.Phases {
		for _, block := range phase.Blocks {
			if block.Name == "Sized low, medium or high" {
				for _, step := range block.Steps {
					inner = append(inner, step.To+": "+step.When)
				}
			}
		}
	}
	for i, want := range meanings {
		if i < 3 && !slices.Contains(inner, want) || i >= 3 && !slices.ContainsFunc(inner, func(s string) bool { return strings.HasSuffix(s, ": "+want) }) {
			t.Errorf("The website's state Sized low, medium or high lacks the inner move %q; it has %q.", want, inner)
		}
	}
	for _, p := range w.GetPhases() {
		if strings.Contains(p.GetSteps(), "points") || regexp.MustCompile(`\bcap\b`).MatchString(p.GetSteps()) {
			t.Errorf("The steps of %s still size in points or name a cap.", p.GetName())
		}
	}
	file := []byte(`{"version": 1, "name": "Build loop", "settings": {"lead_cap_points": 5}}`)
	if _, err := workflow.Parse(file); err == nil || !strings.Contains(err.Error(), "lead_cap_points") {
		t.Errorf("A workflow file with a cap of points returned %v, want a refusal that names the field.", err)
	}
}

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

// labeledEdge is a move of a workflow graph with its label.
type labeledEdge struct{ to, label string }

// requireScreensBranches checks the decision whether screens change by the label of each branch
// (second review M3): the approved page leads to the decision, which has exactly a "yes" and a "no"
// branch. Every path of "yes" to the tests decision passes the block where the owner reads the
// mockups, and "no" reaches the tests decision without any block of mockups. Swapping the two
// labels fails both checks.
func requireScreensBranches(t *testing.T, name string, graph map[string][]labeledEdge, approved, decision, tests, read string, mockup func(string) bool) {
	t.Helper()
	reaches := func(from, to string, avoid func(string) bool) bool {
		seen := map[string]bool{from: true}
		for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
			if queue[0] == to {
				return true
			}
			for _, next := range graph[queue[0]] {
				if !seen[next.to] && (next.to == to || !avoid(next.to)) {
					seen[next.to] = true
					queue = append(queue, next.to)
				}
			}
		}
		return false
	}
	never := func(string) bool { return false }
	if !reaches(approved, decision, never) {
		t.Errorf("In %s, the approved page does not lead to the decision whether screens change.", name)
	}
	branches := map[string]string{}
	for _, edge := range graph[decision] {
		answer, _, _ := strings.Cut(edge.label, ":")
		branches[strings.ToLower(strings.TrimSpace(answer))] = edge.to
	}
	yes, hasYes := branches["yes"]
	no, hasNo := branches["no"]
	if !hasYes || !hasNo || len(graph[decision]) != 2 {
		t.Fatalf("In %s, the decision whether screens change has the branches %v, want exactly yes and no.", name, graph[decision])
	}
	if !mockup(yes) || !reaches(yes, read, never) || !reaches(read, tests, never) ||
		reaches(yes, tests, func(node string) bool { return node == read }) {
		t.Errorf("In %s, the yes branch does not make the mockups and pass the owner's reading before the tests decision.", name)
	}
	if mockup(no) || !reaches(no, tests, mockup) {
		t.Errorf("In %s, the no branch does not reach the tests decision without mockups.", name)
	}
}
