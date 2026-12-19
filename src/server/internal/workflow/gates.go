package workflow

import (
	"fmt"
	"strings"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The gate words of a move. A workflow file names only these words, and the server checks the
// gate of a move when the lead or the owner makes it.
const (
	// GateEndResultAgreed is met when the owner agreed the project's end result.
	GateEndResultAgreed = "end_result_agreed"
	// GateTasksDone is met when every task of the sprint is done or dropped.
	GateTasksDone = "tasks_done"
	// GateReviewClosed holds a sprint for a pending task review, a stuck statement, an open
	// product review or a missing product review of the statements the sprint delivers.
	GateReviewClosed = "review_closed"
	// GateFixUsersCannotSee is met when the sprint is a fix sprint and the lead states with the
	// move that no person using the product would notice the change.
	GateFixUsersCannotSee = "fix_users_cannot_see"
)

// MaxStepsMessageBytes is the largest message that brings a phase's steps to the lead.
const MaxStepsMessageBytes = 32 << 10

// gateScopes names the scope of the moves that each gate word may stand on.
var gateScopes = map[string]webv1.PhaseScope{
	GateEndResultAgreed:   webv1.PhaseScope_PHASE_SCOPE_PROJECT,
	GateTasksDone:         webv1.PhaseScope_PHASE_SCOPE_SPRINT,
	GateReviewClosed:      webv1.PhaseScope_PHASE_SCOPE_SPRINT,
	GateFixUsersCannotSee: webv1.PhaseScope_PHASE_SCOPE_SPRINT,
}

// gateConditions describes the condition of each gate for the lead's message of a phase.
var gateConditions = map[string]string{
	GateEndResultAgreed:   "when the owner agreed the end result",
	GateTasksDone:         "when every task of the sprint is done or dropped",
	GateReviewClosed:      "when every task is done or dropped, no stuck statement waits for the owner, and any product review is clean or accepted. A sprint that delivers an end result statement needs a product review unless agent review is disabled and work was completed",
	GateFixUsersCannotSee: "when the sprint is a fix sprint and the lead states with the move that no person using the product would notice the change",
}

// checkGate returns the reason why a move's gate is not valid in a scope, or nil.
func checkGate(number int, gate string, scope webv1.PhaseScope) error {
	if gate == "" {
		return nil
	}
	own, known := gateScopes[gate]
	if !known {
		return fmt.Errorf("Move %d names a gate that the server does not know.", number)
	}
	if own != scope {
		return fmt.Errorf("Move %d names a gate of %s on a move of %s.", number, scopeWords(own), scopeWords(scope))
	}
	return nil
}

// Facts are what the server knows when it checks a gate.
type Facts struct {
	// EndResultAgreed is true when the owner agreed the project's end result.
	EndResultAgreed bool
	// OpenTasks counts the sprint's tasks that are neither done nor dropped.
	OpenTasks int
	// TasksInReview counts the sprint's tasks in review.
	TasksInReview int
	// Fix is true for a fix sprint.
	Fix bool
	// UsersCannotSee is the lead's statement with the move that no person using the product would
	// notice the change.
	UsersCannotSee bool
	// ProductReviewMissing is true when the sprint delivers a statement but has no product review.
	ProductReviewMissing bool
	// ProductReviewOpen is true when the sprint has a product review that is neither clean nor
	// accepted. A sprint without a product review has none open.
	ProductReviewOpen bool
	// A change to the sprint or its scope invalidates a closed product review.
	ProductReviewStale bool
	// An unresolved plan review still needs another independent verdict.
	PlanReviewOpen bool
	// StuckWaiting is true when a stuck statement of a review of the sprint waits for the owner.
	StuckWaiting bool
}

// Evaluate reports whether a gate is met, and the server's sentence about it. A move without a
// gate is always met, with no sentence. An unknown word is never met.
func Evaluate(gate string, facts Facts) (bool, string) {
	switch gate {
	case "":
		return true, ""
	case GateEndResultAgreed:
		if facts.EndResultAgreed {
			return true, "The owner agreed the end result."
		}
		return false, "The owner has not agreed the end result."
	case GateTasksDone:
		if facts.OpenTasks == 0 {
			return true, "Every task of the sprint is done or dropped."
		}
		return false, count(facts.OpenTasks, "task of the sprint is", "tasks of the sprint are") + " not done or dropped."
	case GateReviewClosed:
		switch {
		case facts.TasksInReview > 0:
			return false, count(facts.TasksInReview, "task of the sprint is", "tasks of the sprint are") + " in review."
		case facts.OpenTasks > 0:
			return Evaluate(GateTasksDone, facts)
		case facts.StuckWaiting:
			return false, "A stuck statement of the sprint's review waits for the owner."
		case facts.PlanReviewOpen:
			return false, "The sprint's plan review is still open."
		case facts.ProductReviewStale:
			return false, "The sprint changed since the product review opened. Start a new product review round for the current work."
		case facts.ProductReviewMissing:
			return false, "The sprint delivers an end result statement and needs a product review."
		case facts.ProductReviewOpen:
			return false, "The sprint's product review is neither clean nor accepted."
		}
		return true, "No task of the sprint is in review, and no review of the sprint holds the move."
	case GateFixUsersCannotSee:
		switch {
		case !facts.Fix:
			return false, "The sprint is not a fix sprint."
		case !facts.UsersCannotSee:
			return false, "The lead must state with the move that no person using the product would notice the change."
		}
		return true, "The sprint is a fix sprint, and the lead states that no person using the product would notice the change."
	}
	return false, "The server does not know this gate."
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// FirstPrompt composes the first input of a project's lead: the goal, a blank line, and the message
// with the steps of the phase that the project is in, which StepsMessage composes. The lead hears
// both in one input. Nothing is cut: it returns false when the whole input exceeds
// MaxStepsMessageBytes, which is the limit of a start's goal, and the caller refuses the start.
func FirstPrompt(goal, steps string) (string, bool) {
	prompt := goal + "\n\n" + steps
	return prompt, len(prompt) <= MaxStepsMessageBytes
}

// StepsMessage composes the message that brings a phase's steps to the lead: the heading, the
// phase's steps, its blocks in their order with the role and the steps of each, the settings that
// apply, and the moves out of the phase with their blocks and gates. A phase without blocks is one
// block, which its lead does, and its message names no block. The message is cut to
// MaxStepsMessageBytes on a character boundary.
func StepsMessage(w *webv1.Workflow, phaseID, heading string) string {
	phase := Phase(w, phaseID)
	var b strings.Builder
	b.WriteString(heading)
	name := phaseID
	if phase != nil {
		name = phase.GetName()
	}
	blocks := phase.GetBlocks()
	if steps := strings.TrimRight(phase.GetSteps(), "\n"); steps != "" {
		// Existing imports retain their original moves and gates. Do not
		// tell a resumed lead to duplicate the server's setup commit.
		if (phaseID == "define" || phaseID == "import") && w.GetName() == "Repository import" {
			steps = strings.Replace(steps, "Never run tests, require test results, request test approvals, fix failing suites or add test checks to the import. The owner can run a separate repository health check under Tests.", "For direct imports, Discover only documents commands and Configure testing saves settings without running tests. Only Configure and run requires one baseline by the import lead on the original commit. Reuse an existing run or recorded deferral. Never require passing suites, fix failures or add test checks to assignments.", 1)
			steps = strings.Replace(steps, "Once all pass, commit .lgtm/studio.json in the project worktree. Use version 1, a short secret-free summary, source set to the full parent commit hash, optional design set to the recorded .fig or .pen path and screens listing every default HTML path.", "Studio automatically commits .lgtm/studio.json on delivery. Leave that file to Studio.", 1)
		}
		b.WriteString("\n\nThe steps of " + name + ":\n" + steps)
	} else if len(blocks) == 0 {
		b.WriteString("\n\n" + name + " has no steps.")
	}
	if len(blocks) > 0 {
		b.WriteString("\n\n" + name + " runs in " + count(len(blocks), "block", "blocks") + ", in this order.")
	}
	for i, block := range blocks {
		fmt.Fprintf(&b, "\n\nBlock %d, %s, is done by %s.", i+1, block.GetName(), roleWords(block.GetRole()))
		if steps := strings.TrimRight(block.GetSteps(), "\n"); steps != "" {
			b.WriteString(" Its steps:\n" + steps)
		} else {
			b.WriteString(" It has no steps.")
		}
	}
	settings := settingsWords(w.GetSettings())
	if w.GetName() == "Repository import" {
		settings = strings.Replace(settings, "Tests are off.", "Sprint tests are off.", 1)
	}
	b.WriteString("\n\nThe settings: " + settings)
	var moves []string
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() != phaseID {
			continue
		}
		line := "- To " + phaseName(w, move.GetToPhaseId())
		if from := move.GetFromBlockId(); from != "" {
			line = "- From the block " + blockName(w, from) + " to " + phaseName(w, move.GetToPhaseId())
		}
		if to := move.GetToBlockId(); to != "" {
			line += ", block " + blockName(w, to)
		}
		line += ", by " + actorWords(move.GetBy()) + " (" + move.GetLabel() + ")"
		if condition := gateConditions[move.GetGate()]; condition != "" {
			line += ", " + condition
		}
		moves = append(moves, line+".")
	}
	if len(moves) == 0 {
		b.WriteString("\n\nNo move leaves " + name + ".")
	} else {
		b.WriteString("\n\nThe moves out of " + name + ":\n" + strings.Join(moves, "\n"))
	}
	return cutText(b.String(), MaxStepsMessageBytes)
}

func phaseName(w *webv1.Workflow, id string) string {
	if phase := Phase(w, id); phase != nil {
		return phase.GetName()
	}
	return id
}

func blockName(w *webv1.Workflow, id string) string {
	if block := Block(w, id); block != nil {
		return block.GetName()
	}
	return id
}

// roleWords names the agent of a block's role.
func roleWords(role webv1.AgentRole) string {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD:
		return "the project lead"
	case webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:
		return "the team lead"
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return "a builder"
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return "a test writer"
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return "a reviewer"
	}
	return "the lead"
}

func actorWords(by webv1.MoveActor) string {
	if by == webv1.MoveActor_MOVE_ACTOR_OWNER {
		return "the owner"
	}
	return "the lead"
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// settingsWords describes the settings of a workflow in sentences.
func settingsWords(s *webv1.WorkflowSettings) string {
	words := []string{
		"Tests are " + onOff(s.GetTests()) + ".",
		"Agent review is " + onOff(s.GetAgentReview()) + ".",
		"Plan review is " + onOff(s.GetPlanReview()) + ".",
	}
	switch s.GetReviewVendor() {
	case webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED:
		words = append(words, "A reviewer of another vendor is preferred.")
	case webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED:
		words = append(words, "A reviewer of another vendor is required.")
	default:
		words = append(words, "A reviewer of any vendor is allowed.")
	}
	if s.GetTestsFirst() {
		words = append(words, "Tests are written first.")
	}
	if s.GetMockupApprovalBeforePlanning() {
		words = append(words, "Sprint planning requires a screen decision and the owner's approval when screens change.")
	}
	words = append(words,
		fmt.Sprintf("A statement is stuck at %d points and %d%% of a round, or after a major or a blocker in %d rounds.",
			s.GetStuckPoints(), s.GetStuckSharePercent(), s.GetStuckRounds()),
		fmt.Sprintf("Product review has %d full rounds.", s.GetFullRounds()))
	if s.GetApprovalFromRound() > 0 {
		words = append(words, fmt.Sprintf("Both reviews require owner approval from round %d onward.", s.GetApprovalFromRound()))
	}
	if s.GetPlanReview() {
		words = append(words, "Plan review allows one full round. Later rounds check only unresolved blockers, even after a scope note. Get owner approval before round 3 and each later round, or earlier if required.")
	}
	return strings.Join(words, " ")
}

// cutText returns s cut to at most limit bytes on a character boundary.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
