// Package workflow holds the Workflow part: the build loop that ships with the server, the checks
// of a valid workflow file, the order of overrides, the copy of a workflow that a sprint keeps,
// and GetWorkflow.
//
// A workflow is a file of JSON that uses the names of the contract's Workflow message. The server
// ships one workflow, the build loop, in build-loop.json. The server's settings may name a folder
// of workflow files. A file build-loop.json in that folder replaces the shipped workflow for the
// whole server, and a file repositories/<repository identifier>.json replaces it for the projects
// of one repository. The first valid file in the order repository, server, shipped is a project's
// effective workflow.
package workflow

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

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
	// MaxIDBytes is the longest identifier of a phase, as MoveSprintRequest bounds it, and of a
	// block.
	MaxIDBytes = 64
	// MaxBlocks is the largest number of blocks of one phase.
	MaxBlocks = 32

	maxNameBytes  = 256
	maxLabelBytes = 256
	maxPhases     = 64
	maxMoves      = 256
	maxPercent    = 100
)

// phaseID is the form of the identifier of a phase or a block: lowercase letters, digits, "_" and
// "-".
var phaseID = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

//go:embed build-loop.json
var shippedFile []byte

//go:embed repository-import.json
var importFile []byte

func importWorkflow() (Effective, error) {
	w, err := Parse(importFile)
	return Effective{Workflow: w, Source: webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED, Body: importFile, SHA256: sha256.Sum256(importFile)}, err
}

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
// A valid workflow has the format version 1 and a name. It has at most 64 phases, at least one of
// them of a sprint. Each phase has a unique identifier, a name, a scope, a lane, and steps of at
// most 24 kibibytes. A phase has at most 32 blocks. Each block has an identifier that is unique
// among the blocks of the workflow, a name, and a role that does work of a project. The steps of a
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
	phases := w.GetPhases()
	if len(phases) == 0 || len(phases) > maxPhases {
		add("The workflow must have from 1 to %d phases.", maxPhases)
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
		problems = append(problems, blockProblems(phase, blocks)...)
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
		if scope == webv1.PhaseScope_PHASE_SCOPE_SPRINT && !has {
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
func blockProblems(phase *webv1.WorkflowPhase, blocks map[string]string) []string {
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
		if !workRole(block.GetRole()) {
			add("The block %q names no role that does work of a project.", blockID)
		}
		if !validText(block.GetSteps(), MaxStepsBytes) {
			add("The steps of the block %q are not valid text.", blockID)
		}
	}
	if len(phase.GetBlocks()) > 0 && total > MaxStepsBytes {
		add("The steps of the phase %q and its blocks are longer than %d bytes together.", id, MaxStepsBytes)
	}
	return problems
}

// workRole reports whether an agent of the role does the work of a project: a lead or a worker. A
// repository's own agent does not.
func workRole(role webv1.AgentRole) bool {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, webv1.AgentRole_AGENT_ROLE_BUILDER,
		webv1.AgentRole_AGENT_ROLE_TEST_WRITER, webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return true
	}
	return false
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
// phase's identifier, name and steps, done by its lead: the project lead for a phase of the project
// and the team lead for a phase of a sprint. The caller must not change the blocks.
func Blocks(phase *webv1.WorkflowPhase) []*webv1.WorkflowBlock {
	if phase == nil {
		return nil
	}
	if len(phase.GetBlocks()) > 0 {
		return phase.GetBlocks()
	}
	role := webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
	if phase.GetScope() == webv1.PhaseScope_PHASE_SCOPE_PROJECT {
		role = webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	}
	return []*webv1.WorkflowBlock{{Id: phase.GetId(), Name: phase.GetName(), Role: role, Steps: phase.GetSteps()}}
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
	// File is the file's name relative to the server's folder of workflow files. It is empty for
	// the shipped workflow.
	File string
	// Body is the file's bytes: the copy that a sprint keeps.
	Body []byte
	// SHA256 is the SHA-256 of Body.
	SHA256 [sha256.Size]byte
	// Problems lists each override that was not valid and was passed over.
	Problems []Problem
}

// Problem is an override that was not valid.
type Problem struct {
	Source webv1.WorkflowSource
	File   string
	Reason string
}

// Response returns the answer of GetWorkflow for the effective workflow.
func (e Effective) Response() *webv1.GetWorkflowResponse {
	problems := make([]*webv1.WorkflowProblem, 0, len(e.Problems))
	for _, p := range e.Problems {
		problems = append(problems, &webv1.WorkflowProblem{Source: p.Source, File: p.File, Reason: p.Reason})
	}
	return &webv1.GetWorkflowResponse{
		Workflow: proto.CloneOf(e.Workflow),
		Source:   e.Source,
		File:     e.File,
		Sha256:   append([]byte(nil), e.SHA256[:]...),
		Problems: problems,
	}
}

var shipped = sync.OnceValue(func() Effective {
	workflow, err := Parse(shippedFile)
	if err != nil {
		// The file is part of the server's build, and a test reads it.
		panic(err)
	}
	return Effective{
		Workflow: workflow,
		Source:   webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED,
		Body:     shippedFile,
		SHA256:   sha256.Sum256(shippedFile),
	}
})

// Shipped returns the workflow that ships with the server.
func Shipped() Effective {
	e := shipped()
	e.Problems = nil
	return e
}
