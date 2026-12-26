// Package workflow holds the agent profiles and the workflows as data, the runs of workflows, and
// what each agent may do in its run.
//
// A definition is an agent profile or a workflow. Some ship with the server, some are global and kept
// by the server, and some are files of a repository. Every version is kept. A run keeps the versions
// that it started with. The authority of an agent is its current assignment: the profile that its run
// keeps, and the place of the workflow that it has. A role grants nothing.
package workflow

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	// FormatVersion is the only version of the file format that the server reads.
	FormatVersion = 1
	// MaxFileBytes is the largest workflow file that the server reads.
	MaxFileBytes = 192 << 10
	// MaxStepsBytes bounds the steps of one phase. The message that brings a phase's steps to the
	// lead holds at most 32 kibibytes, so the steps leave room for the phase's name, its settings
	// and its moves.
	MaxStepsBytes = 24 << 10
	// maxInstructionsBytes bounds the instructions of a step that the server runs. The start of its
	// agent carries them whole after the profile's prompt, within roles.MaxInstructionsBytes.
	maxInstructionsBytes = 11 << 10
	// MaxIDBytes is the longest identifier of a phase, as MoveSprintRequest bounds it, and of a
	// block.
	MaxIDBytes = 64
	// MaxBlocks is the largest number of blocks of one phase.
	MaxBlocks = 32

	// MaxAgents is the largest number of places of a workflow, and MaxServerSteps of its steps.
	MaxAgents      = 32
	MaxServerSteps = 32

	maxNameBytes  = 256
	maxLabelBytes = 256
	maxPhases     = 64
	maxMoves      = 256
	maxPercent    = 100
)

// phaseID is the form of the identifier of a phase or a block: lowercase letters, digits, "_" and
// "-".
var phaseID = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// Parse reads a workflow file and checks that it is valid. The error is one sentence for the
// owner that names what is wrong; it never quotes the file beyond the name of a field.
func Parse(data []byte) (*webv1.Workflow, error) {
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("The file is larger than %d bytes.", MaxFileBytes)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("The file is not UTF-8 text.")
	}
	var workflow webv1.Workflow
	if err := (protojson.UnmarshalOptions{}).Unmarshal(data, &workflow); err != nil {
		return nil, errors.New("The file is not a workflow in JSON: " + shortReason(err.Error()))
	}
	if err := Check(&workflow); err != nil {
		return nil, err
	}
	return &workflow, nil
}

// maxStepAttempts bounds how often a step is done again.
const maxStepAttempts = 20

// shortReason keeps the decoder's reason to one bounded line.
func shortReason(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	const limit = 256
	if len(reason) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(reason[cut]) {
			cut--
		}
		reason = reason[:cut] + "…"
	}
	return strings.TrimSuffix(reason, ".") + "."
}

// Check returns the first reason why a workflow is not valid, or nil.
func Check(w *webv1.Workflow) error {
	if problems := Problems(w); len(problems) > 0 {
		return errors.New(problems[0])
	}
	return nil
}

// Problems returns every reason why a workflow is not valid, in the order of the file, each naming
// its place. A valid workflow has none.
//
// A valid workflow has the format version 1 and a name. It has at most 64 phases, and with
// phases at least one of them is of a sprint. Each phase has a unique identifier, a name, a scope, a lane, and steps of at
// most 24 kibibytes. A phase has at most 32 blocks. Each block has an identifier that is unique
// among the blocks of the workflow, a name, and an agent of the workflow. The steps of a
// phase and of its blocks hold at most 24 kibibytes together. Each scope that has phases has
// exactly one first phase. Each move leaves and enters known phases of one scope, names only blocks
// of those phases, is made by the lead or the owner, names a gate from the server's list that
// applies to its scope, or none, and has a label. No two moves share their phases and their actor. The settings are present, name a rule for the vendor of a reviewer, and
// hold a share of at most 100 percent. A move gets at most one problem, its first.
func Problems(w *webv1.Workflow) []string {
	if w == nil {
		return []string{"The workflow is empty."}
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if w.GetVersion() != FormatVersion {
		add("The workflow's version must be %d.", FormatVersion)
	}
	if !validLine(w.GetName(), maxNameBytes) {
		add("The workflow's name is missing or not valid.")
	}
	if !definitionID.MatchString(w.GetId()) {
		add("The workflow's identifier is missing or not valid.")
	}
	phases := w.GetPhases()
	if len(phases) > maxPhases {
		add("The workflow has more than %d phases.", maxPhases)
	}
	if len(phases) == 0 && len(w.GetSteps()) == 0 {
		add("The workflow has no phase and no step.")
	}
	agents := map[string]bool{}
	for _, agent := range w.GetAgents() {
		agents[agent.GetId()] = true
	}
	scopes := make(map[string]webv1.PhaseScope, len(phases))
	firsts := map[webv1.PhaseScope]int{}
	// blocks maps the identifier of each block to the identifier of its phase.
	blocks := map[string]string{}
	for i, phase := range phases {
		number := i + 1
		id := phase.GetId()
		if len(id) > MaxIDBytes || !phaseID.MatchString(id) {
			add("Phase %d has an identifier that is not valid.", number)
			continue
		}
		if _, seen := scopes[id]; seen {
			add("Phase %d repeats the identifier %q.", number, id)
			continue
		}
		if !validLine(phase.GetName(), maxNameBytes) {
			add("The phase %q has a name that is missing or not valid.", id)
		}
		switch phase.GetScope() {
		case webv1.PhaseScope_PHASE_SCOPE_PROJECT, webv1.PhaseScope_PHASE_SCOPE_SPRINT:
		default:
			add("The phase %q has no scope.", id)
		}
		switch phase.GetLane() {
		case webv1.SprintLane_SPRINT_LANE_PLANNED, webv1.SprintLane_SPRINT_LANE_IN_PROGRESS,
			webv1.SprintLane_SPRINT_LANE_REVIEW, webv1.SprintLane_SPRINT_LANE_DONE:
		default:
			add("The phase %q has no lane.", id)
		}
		if !validText(phase.GetSteps(), MaxStepsBytes) {
			add("The steps of the phase %q are longer than %d bytes or not valid text.", id, MaxStepsBytes)
		}
		if len(phase.GetBlocks()) == 0 && !agents[phase.GetAgent()] {
			add("The phase %q names no agent of the workflow.", id)
		}
		problems = append(problems, requirementProblems("phase", id, phase.GetRequires())...)
		problems = append(problems, blockProblems(phase, blocks, agents)...)
		scopes[id] = phase.GetScope()
		if phase.GetFirst() {
			firsts[phase.GetScope()]++
		}
	}
	for _, scope := range []webv1.PhaseScope{webv1.PhaseScope_PHASE_SCOPE_PROJECT, webv1.PhaseScope_PHASE_SCOPE_SPRINT} {
		has := false
		for _, s := range scopes {
			has = has || s == scope
		}
		if scope == webv1.PhaseScope_PHASE_SCOPE_SPRINT && !has && len(phases) > 0 {
			add("The workflow has no phase of a sprint.")
		}
		if has && firsts[scope] != 1 {
			add("The phases of %s must have exactly one first phase.", scopeWords(scope))
		}
	}
	moves := w.GetMoves()
	if len(moves) > maxMoves {
		add("The workflow has more than %d moves.", maxMoves)
	}
	type moveKey struct {
		from, to string
		by       webv1.MoveActor
	}
	seen := make(map[moveKey]bool, len(moves))
	for i, move := range moves {
		if problem := checkMove(i+1, move, scopes, blocks); problem != "" {
			problems = append(problems, problem)
			continue
		}
		key := moveKey{move.GetFromPhaseId(), move.GetToPhaseId(), move.GetBy()}
		if seen[key] {
			add("Move %d repeats an earlier move.", i+1)
		}
		seen[key] = true
	}
	problems = append(problems, agentProblems(w, scopes, blocks)...)
	problems = append(problems, stepProblems(w, scopes, blocks, agents)...)
	if len(phases) == 0 {
		return problems
	}
	settings := w.GetSettings()
	if settings == nil {
		add("The workflow has no settings.")
		return problems
	}
	switch settings.GetReviewVendor() {
	case webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED, webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED,
		webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_ANY:
	default:
		add("The settings name no rule for the vendor of a reviewer.")
	}
	if settings.GetStuckSharePercent() > maxPercent {
		add("The settings' share of a stuck statement is more than 100 percent.")
	}
	return problems
}

// blockProblems returns the problems of the blocks of one phase, and adds each block that has a
// valid, new identifier to blocks.
func blockProblems(phase *webv1.WorkflowPhase, blocks map[string]string, agents map[string]bool) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	id := phase.GetId()
	if len(phase.GetBlocks()) > MaxBlocks {
		add("The phase %q has more than %d blocks.", id, MaxBlocks)
		return problems
	}
	total := len(phase.GetSteps())
	for i, block := range phase.GetBlocks() {
		number := i + 1
		total += len(block.GetSteps())
		blockID := block.GetId()
		if len(blockID) > MaxIDBytes || !phaseID.MatchString(blockID) {
			add("Block %d of the phase %q has an identifier that is not valid.", number, id)
			continue
		}
		if _, seen := blocks[blockID]; seen {
			add("Block %d of the phase %q repeats the identifier %q.", number, id, blockID)
			continue
		}
		blocks[blockID] = id
		if !validLine(block.GetName(), maxNameBytes) {
			add("The block %q has a name that is missing or not valid.", blockID)
		}
		if !agents[block.GetAgent()] {
			add("The block %q names no agent of the workflow.", blockID)
		}
		problems = append(problems, requirementProblems("block", blockID, block.GetRequires())...)
		if !validText(block.GetSteps(), MaxStepsBytes) {
			add("The steps of the block %q are not valid text.", blockID)
		}
	}
	if len(phase.GetBlocks()) > 0 && total > MaxStepsBytes {
		add("The steps of the phase %q and its blocks are longer than %d bytes together.", id, MaxStepsBytes)
	}
	return problems
}

// requirementProblems returns the problems of the actions that a part of a workflow declares.
func requirementProblems(kind, id string, requires []*webv1.WorkflowRequirement) []string {
	var problems []string
	if len(requires) > MaxBlocks {
		return []string{fmt.Sprintf("The %s %q declares more than %d actions.", kind, id, MaxBlocks)}
	}
	for _, r := range requires {
		_, tool := agentactions.Of(r.GetAction())
		if !tool && !agentactions.Known(r.GetAction()) {
			problems = append(problems, fmt.Sprintf("The %s %q declares the unknown action %q.", kind, id, r.GetAction()))
		}
		if r.GetTarget() != "" && !validLine(r.GetTarget(), maxNameBytes) {
			problems = append(problems, fmt.Sprintf("The %s %q declares a target that is not valid.", kind, id))
		}
	}
	return problems
}

// agentProblems returns the problems of the places of a workflow. Each place has a unique
// identifier and a profile, and names only places, phases and steps of the workflow.
func agentProblems(w *webv1.Workflow, scopes map[string]webv1.PhaseScope, blocks map[string]string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	places := w.GetAgents()
	if len(places) == 0 || len(places) > MaxAgents {
		add("The workflow must have from 1 to %d agents.", MaxAgents)
		return problems
	}
	known := map[string]bool{}
	for i, place := range places {
		id := place.GetId()
		if len(id) > MaxIDBytes || !phaseID.MatchString(id) {
			add("Agent %d has an identifier that is not valid.", i+1)
		} else if known[id] {
			add("Agent %d repeats the identifier %q.", i+1, id)
		}
		known[id] = true
		if !definitionID.MatchString(place.GetProfile()) {
			add("The agent %q names no profile.", id)
		}
		if _, ok := webv1.AgentFolder_name[int32(place.GetFolder())]; !ok || place.GetFolder() == 0 {
			add("The agent %q does not say in which folder it works.", id)
		} else if i == 0 && place.GetFolder() != webv1.AgentFolder_AGENT_FOLDER_OWN {
			add("The first agent %q has no lead, so it works in a folder of its own.", id)
		} else if len(place.GetStarts()) > 0 && place.GetFolder() != webv1.AgentFolder_AGENT_FOLDER_OWN {
			add("The agent %q starts others, so it works in a folder of its own.", id)
		}
		if _, ok := webv1.AgentWork_name[int32(place.GetWork())]; !ok || place.GetWork() == 0 {
			add("The agent %q does not say what it does.", id)
		} else if place.GetWork() == webv1.AgentWork_AGENT_WORK_EXPLORE && w.GetId() != RepositoryImport {
			add("The agent %q explores, which only Studio's import has.", id)
		}
		area := place.GetWorkArea()
		_, valid := webv1.ModelWorkArea_name[int32(area)]
		if !valid || area <= webv1.ModelWorkArea_MODEL_WORK_AREA_NONE ||
			area == webv1.ModelWorkArea_MODEL_WORK_AREA_ANY && place.GetWork() == webv1.AgentWork_AGENT_WORK_BUILD {
			add("The agent %q names no work area for its model.", id)
		}
	}
	steps := map[string]bool{}
	for _, step := range w.GetSteps() {
		steps[step.GetId()] = true
	}
	for _, place := range places {
		for _, other := range slices.Concat(place.GetStarts(), place.GetDelegatesTo(), place.GetResultsFrom()) {
			if !known[other] {
				add("The agent %q names the agent %q, which the workflow does not have.", place.GetId(), other)
			}
		}
		if slices.Contains(place.GetStarts(), places[0].GetId()) {
			add("The agent %q starts %q, which starts with the project.", place.GetId(), places[0].GetId())
		}
		for _, id := range place.GetApproves() {
			if _, phase := scopes[id]; !phase && !steps[id] {
				add("The agent %q approves %q, which is no phase and no step of the workflow.", place.GetId(), id)
			}
		}
	}
	for _, move := range w.GetMoves() {
		if _, phase := scopes[move.GetFromPhaseId()]; !phase || move.GetBy() != webv1.MoveActor_MOVE_ACTOR_LEAD {
			continue
		}
		if !slices.ContainsFunc(places, func(p *webv1.WorkflowAgent) bool {
			return slices.Contains(p.GetApproves(), move.GetFromPhaseId())
		}) {
			add("No agent may move work out of the phase %q.", move.GetFromPhaseId())
		}
	}
	return problems
}

// stepProblems returns the problems of the steps that the server runs.
func stepProblems(w *webv1.Workflow, scopes map[string]webv1.PhaseScope, blocks map[string]string, agents map[string]bool) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	steps := w.GetSteps()
	if len(steps) == 0 {
		return nil
	}
	if len(w.GetPhases()) > 0 {
		add("A workflow has phases or steps, and not both.")
	}
	if len(steps) > MaxServerSteps {
		add("The workflow has more than %d steps.", MaxServerSteps)
		return problems
	}
	known := map[string]bool{}
	first := 0
	for i, step := range steps {
		id := step.GetId()
		_, phase := scopes[id]
		if len(id) > MaxIDBytes || !phaseID.MatchString(id) || phase || blocks[id] != "" {
			add("Step %d has an identifier that is not valid.", i+1)
			continue
		}
		if known[id] {
			add("Step %d repeats the identifier %q.", i+1, id)
			continue
		}
		if !validLine(step.GetName(), maxNameBytes) {
			add("The step %q has a name that is missing or not valid.", id)
		}
		if !validText(step.GetInstructions(), maxInstructionsBytes) {
			add("The instructions of the step %q are longer than %d bytes or not valid text.", id, maxInstructionsBytes)
		}
		if step.GetMaxAttempts() > maxStepAttempts {
			add("The step %q has more than %d attempts.", id, maxStepAttempts)
		}
		switch {
		case step.GetWorkflow() != "":
			switch {
			case !definitionID.MatchString(step.GetWorkflow()):
				add("The step %q starts a workflow whose identifier is not valid.", id)
			case step.GetWorkflow() == w.GetId():
				add("The step %q starts its own workflow.", id)
			case step.GetAgent() != "" || step.GetDecision() || len(step.GetRequires()) > 0:
				add("The step %q starts a workflow, so it has no agent, no decision and no action.", id)
			}
		case step.GetAgent() == "" && !step.GetDecision():
			add("The step %q names no agent and no workflow.", id)
		case step.GetAgent() != "" && !agents[step.GetAgent()]:
			add("The step %q names an agent that the workflow does not have.", id)
		case step.GetDecision() && step.GetAgent() != "" && !slices.Contains(Place(w, step.GetAgent()).GetApproves(), id):
			add("The agent of the step %q may not approve it.", id)
		}
		if step.GetDecision() && len(step.GetAfter()) == 0 {
			add("The step %q decides about no earlier step.", id)
		}
		if len(step.GetAfter()) == 0 {
			first++
			if step.GetAgent() != w.GetAgents()[0].GetId() && step.GetAgent() != "" {
				add("The first step %q must be of the first agent, which starts with the project.", id)
			}
		}
		// A step follows only steps above it, so the steps have no circle.
		for _, before := range step.GetAfter() {
			if !known[before] {
				add("The step %q follows %q, which is no step above it.", id, before)
			}
		}
		problems = append(problems, requirementProblems("step", id, step.GetRequires())...)
		known[id] = true
	}
	if first != 1 {
		add("The workflow must have exactly one first step.")
	}
	return problems
}

// Place returns the place of the given identifier, or nil.
func Place(w *webv1.Workflow, id string) *webv1.WorkflowAgent {
	for _, place := range w.GetAgents() {
		if place.GetId() == id {
			return place
		}
	}
	return nil
}

// Step returns the step of the given identifier, or nil.
func Step(w *webv1.Workflow, id string) *webv1.WorkflowStep {
	for _, step := range w.GetSteps() {
		if step.GetId() == id {
			return step
		}
	}
	return nil
}

// checkMove returns the first problem of one move, or an empty string. blocks maps each block to
// its phase.
func checkMove(number int, move *webv1.WorkflowMove, scopes map[string]webv1.PhaseScope, blocks map[string]string) string {
	from, fromKnown := scopes[move.GetFromPhaseId()]
	to, toKnown := scopes[move.GetToPhaseId()]
	if !fromKnown || !toKnown {
		return fmt.Sprintf("Move %d names a phase that the workflow does not have.", number)
	}
	if move.GetFromPhaseId() == move.GetToPhaseId() {
		return fmt.Sprintf("Move %d leaves and enters the same phase.", number)
	}
	if from != to {
		return fmt.Sprintf("Move %d joins a phase of the project and a phase of a sprint.", number)
	}
	if b := move.GetFromBlockId(); b != "" && blocks[b] != move.GetFromPhaseId() {
		return fmt.Sprintf("Move %d names a block that its phase does not have.", number)
	}
	if b := move.GetToBlockId(); b != "" && blocks[b] != move.GetToPhaseId() {
		return fmt.Sprintf("Move %d names a block that its phase does not have.", number)
	}
	switch move.GetBy() {
	case webv1.MoveActor_MOVE_ACTOR_LEAD, webv1.MoveActor_MOVE_ACTOR_OWNER:
	default:
		return fmt.Sprintf("Move %d names neither the lead nor the owner.", number)
	}
	if err := checkGate(number, move.GetGate(), from); err != nil {
		return err.Error()
	}
	if !validLine(move.GetLabel(), maxLabelBytes) {
		return fmt.Sprintf("Move %d has a label that is missing or not valid.", number)
	}
	return ""
}

func scopeWords(scope webv1.PhaseScope) string {
	if scope == webv1.PhaseScope_PHASE_SCOPE_PROJECT {
		return "the project"
	}
	return "a sprint"
}

// validLine reports whether a name or a label is nonblank, short enough, and free of control
// characters.
func validLine(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// validText reports whether steps are short enough and hold no control character other than a
// line break or a tab.
func validText(s string, limit int) bool {
	return len(s) <= limit && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f
	})
}

// Phase returns the phase of the given identifier, or nil.
func Phase(w *webv1.Workflow, id string) *webv1.WorkflowPhase {
	for _, phase := range w.GetPhases() {
		if phase.GetId() == id {
			return phase
		}
	}
	return nil
}

// Blocks returns the blocks of a phase in their order. A phase without blocks is one block with the
// phase's identifier, name and steps, done by the agent of the phase. The caller must not change the
// blocks.
func Blocks(phase *webv1.WorkflowPhase) []*webv1.WorkflowBlock {
	if phase == nil {
		return nil
	}
	if len(phase.GetBlocks()) > 0 {
		return phase.GetBlocks()
	}
	return []*webv1.WorkflowBlock{{Id: phase.GetId(), Name: phase.GetName(), Agent: phase.GetAgent(), Steps: phase.GetSteps(), Requires: phase.GetRequires()}}
}

// Block returns the block of the given identifier in a workflow, or nil.
func Block(w *webv1.Workflow, id string) *webv1.WorkflowBlock {
	for _, phase := range w.GetPhases() {
		for _, block := range phase.GetBlocks() {
			if block.GetId() == id {
				return block
			}
		}
	}
	return nil
}

// FirstPhase returns the first phase of a scope, or nil when the workflow has none.
func FirstPhase(w *webv1.Workflow, scope webv1.PhaseScope) *webv1.WorkflowPhase {
	for _, phase := range w.GetPhases() {
		if phase.GetScope() == scope && phase.GetFirst() {
			return phase
		}
	}
	return nil
}

// Moves returns the moves of the workflow from one phase to another, one for each actor.
func Moves(w *webv1.Workflow, from, to string) []*webv1.WorkflowMove {
	var moves []*webv1.WorkflowMove
	for _, move := range w.GetMoves() {
		if move.GetFromPhaseId() == from && move.GetToPhaseId() == to {
			moves = append(moves, move)
		}
	}
	return moves
}

// Effective is a project's effective workflow and where it came from.
type Effective struct {
	// Workflow is the parsed workflow. The caller must not change it.
	Workflow *webv1.Workflow
	// Source is where the workflow came from.
	Source webv1.WorkflowSource
	// Ref and Version name the version of the definition. The version is 0 for a shipped one.
	Ref     *webv1.DefinitionRef
	Version uint32
	// Body is the content's bytes: the copy that a run and a sprint keep.
	Body []byte
	// SHA256 is the SHA-256 of Body.
	SHA256 [sha256.Size]byte
}

// Response returns the answer of GetWorkflow for the effective workflow.
func (e Effective) Response() *webv1.GetWorkflowResponse {
	return &webv1.GetWorkflowResponse{
		Workflow: proto.CloneOf(e.Workflow),
		Source:   e.Source,
		Sha256:   append([]byte(nil), e.SHA256[:]...),
	}
}
