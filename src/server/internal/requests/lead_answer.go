package requests

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A lead answers a permission request of its own worker, issue 1904. The owner decided on
// 2026-12-04 that a lead may answer a worker's request that the lead's own level allows. The
// orchestrating session read that rule as follows, and the owner has not confirmed the reading:
//
//   - A lead may allow a request only when its own effective level would let it do the same action
//     without asking (leadLevelAllows), and no denying rule of the project matches the request.
//     The subject must be whole (wholeSubject), so that every denying rule can be tested.
//   - A lead may always deny a request of the actions Read, Edit, Execute, Fetch and Tool.
//   - A question, and a request of the action Mode, Sandbox or personal file, stay with the owner.
//   - An answer counts once and makes no standing rule. The first answer of the lead or of the
//     owner counts, because both lock the request and close only an open one.
//   - The request's record names the lead as the answerer.

// leadAllow is whether a worker's lead may allow a request, and why not.
type leadAllow int

const (
	// leadMayAllowIt: the lead's own level would do the same without asking.
	leadMayAllowIt leadAllow = iota
	// leadNoWorker: the request is not a worker's, so it has no lead that may answer.
	leadNoWorker
	// leadOwnerOnly: a question, or a request of the action Mode, Sandbox or personal file.
	leadOwnerOnly
	// leadAboveLevel: the lead's own level would ask before the same action.
	leadAboveLevel
	// leadRuleDenies: a denying rule of the project matches the request.
	leadRuleDenies
	// leadSubjectIncomplete: the subject was shortened or could not be read, so no rule can be tested.
	leadSubjectIncomplete
	// leadWorkerLevel: the worker's own effective level no longer allows the request.
	leadWorkerLevel
)

func (a leadAllow) ok() bool { return a == leadMayAllowIt }

// leadAnswerable reports whether a lead may answer the request at all: a permission request that
// a harness asked, of the actions Read, Edit, Execute, Fetch or Tool.
func leadAnswerable(request stored) bool {
	return request.kind == permissionKind && !request.byTool && ruleAction(linkv1.RequestAction(request.action))
}

// leadLevelAllows reports whether a lead at the level would do the action of the subject without
// asking. The levels follow the modes of the harnesses, read in the way that holds on each harness:
//
//   - Read only and Ask before every change read files without asking.
//   - Edit without asking and Automatic review also change files without asking. Automatic review
//     sends a command to a reviewer or to the owner on some harnesses, so it does not count as a
//     command without asking.
//   - Full access does every action without asking.
//
// Below Full access, the files of a Read or Edit request must all resolve inside the folder of the
// worker that asked, because a harness asks before it reaches outside its working folder.
func leadLevelAllows(s subject, level webv1.PermissionLevel) bool {
	full := level >= webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	switch s.action {
	case linkv1.RequestAction_REQUEST_ACTION_READ:
		return full || level >= webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && filesInsideFolder(s)
	case linkv1.RequestAction_REQUEST_ACTION_EDIT:
		return full || level >= webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING && filesInsideFolder(s)
	case linkv1.RequestAction_REQUEST_ACTION_EXECUTE, linkv1.RequestAction_REQUEST_ACTION_FETCH,
		linkv1.RequestAction_REQUEST_ACTION_TOOL:
		return full
	default:
		return false
	}
}

// filesInsideFolder reports whether the request names files that all resolve inside the folder of
// the agent that asked.
func filesInsideFolder(s subject) bool {
	if s.files == nil {
		return false
	}
	_, ok := filesFolder(s.folder, s.files)
	return ok
}

// judgeLead decides whether a lead at the level may allow the request, given the project's rules.
func judgeLead(request stored, level webv1.PermissionLevel, rules []rule) (leadAllow, error) {
	if !leadAnswerable(request) {
		return leadOwnerOnly, nil
	}
	s, err := request.subject()
	if err != nil {
		return 0, err
	}
	// A denying rule of the owner must be tested before a lead allows, so a subject that the server
	// cannot test in full stays with the owner. Review finding 1 of issue 1904.
	if !wholeSubject(s) {
		return leadSubjectIncomplete, nil
	}
	if !leadLevelAllows(s, level) {
		return leadAboveLevel, nil
	}
	for _, r := range rules {
		if !r.allow && r.matches(s) {
			return leadRuleDenies, nil
		}
	}
	return leadMayAllowIt, nil
}

// judgeLeadAllow is the one check of a lead's allow, which the waits, the wait notice and
// answer_worker share: the worker's own level must still allow the request, and then judgeLead
// decides with the lead's level and the project's rules. Review finding 5 of issue 1904.
func judgeLeadAllow(request stored, workerLevel, leadLevel webv1.PermissionLevel, rules []rule) (leadAllow, error) {
	if !leadAnswerable(request) {
		return leadOwnerOnly, nil
	}
	permission, err := request.permission()
	if err != nil {
		return 0, err
	}
	if refusedByLevel(permission, workerLevel) {
		return leadWorkerLevel, nil
	}
	return judgeLead(request, leadLevel, rules)
}

// leadAnswerers judges the requests of several agents, and reads each agent's lead, each agent's
// effective level and each project's rules once.
type leadAnswerers struct {
	leads  map[string]string
	levels map[string]webv1.PermissionLevel
	rules  map[string][]rule
}

// level returns the agent's effective level, read once.
func (a *leadAnswerers) level(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error) {
	if level, known := a.levels[agentID]; known {
		return level, nil
	}
	level, err := agents.EffectiveLevel(ctx, q, agentID)
	if err != nil {
		return 0, err
	}
	a.levels[agentID] = level
	return level, nil
}

func newLeadAnswerers() *leadAnswerers {
	return &leadAnswerers{leads: map[string]string{}, levels: map[string]webv1.PermissionLevel{}, rules: map[string][]rule{}}
}

// leadOf returns the lead that started the agent, or "" for an agent that is no worker.
func leadOf(ctx context.Context, q machines.Querier, agentID string) (string, error) {
	var lead *string
	err := q.QueryRow(ctx, `SELECT CASE WHEN role IN ('explorer', 'builder', 'test_writer', 'reviewer', 'team_lead')
    THEN started_by_agent_id END FROM agents WHERE id = $1`,
		agentID).Scan(&lead)
	if errors.Is(err, pgx.ErrNoRows) || lead == nil {
		return "", nil
	}
	return *lead, err
}

// mayAllow decides whether the lead of the request's agent may allow the request.
func (a *leadAnswerers) mayAllow(ctx context.Context, q machines.Querier, request stored) (leadAllow, error) {
	if !leadAnswerable(request) {
		return leadOwnerOnly, nil
	}
	lead, known := a.leads[request.agentID]
	if !known {
		var err error
		if lead, err = leadOf(ctx, q, request.agentID); err != nil {
			return 0, err
		}
		a.leads[request.agentID] = lead
	}
	if lead == "" {
		return leadNoWorker, nil
	}
	workerLevel, err := a.level(ctx, q, request.agentID)
	if err != nil {
		return 0, err
	}
	level, err := a.level(ctx, q, lead)
	if err != nil {
		return 0, err
	}
	rules, known := a.rules[request.projectID]
	if !known {
		if rules, err = loadRules(ctx, q, request.projectID); err != nil {
			return 0, err
		}
		a.rules[request.projectID] = rules
	}
	return judgeLeadAllow(request, workerLevel, level, rules)
}

// leadRefusal is a refusal of answer_worker that the lead reads.
func leadRefusal(kind linkv1.ToolRefusalKind, sentence string) error {
	return &agents.WorkerRefusal{Kind: kind, Sentence: sentence}
}

var (
	errLeadUnknownRequest = leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_REQUEST,
		"The request does not exist, or it is not a request of one of your workers.")
	errLeadRequestClosed = leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_CLOSED,
		"The request no longer waits. It was answered or it closed.")
	errLeadMachineAway = leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
		"The worker's machine is not connected, so the answer cannot reach it now. The request still waits.")
)

// AnswerWorker answers the tool answer_worker of a lead: it allows or denies, once, an open
// permission request of one of the lead's own workers. It runs in Link's write of the call, which
// holds the lock of the lead's machine. A worker that its project placed on another machine has its
// machine locked here without waiting, as start_worker and message_worker do, and that machine must
// be connected for the answer to reach the worker. A rule that the call breaks is a
// *agents.WorkerRefusal.
func (s *Service) AnswerWorker(ctx context.Context, tx *store.Tx, machineID, leadID string, req *linkv1.AnswerWorkerRequest) (*linkv1.AnswerWorkerResult, error) {
	decision := req.GetDecision()
	if decision != linkv1.RequestDecision_REQUEST_DECISION_ALLOW && decision != linkv1.RequestDecision_REQUEST_DECISION_DENY {
		return nil, leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The argument decision must be allow or deny.")
	}
	if !requestID.MatchString(req.GetRequestId()) {
		return nil, leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
			"The argument request_id must be the identifier of a request, as list_workers or read_worker names it.")
	}
	// The worker comes first, so that no other lead's request locks a machine.
	var workerMachine, workerID string
	err := tx.QueryRow(ctx, `SELECT q.machine_id, q.agent_id FROM requests q WHERE q.id = $1 AND `+visibleRequest,
		req.GetRequestId()).Scan(&workerMachine, &workerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errLeadUnknownRequest
	}
	if err != nil {
		return nil, err
	}
	if lead, err := leadOf(ctx, tx, workerID); err != nil {
		return nil, err
	} else if lead == "" || lead != leadID {
		return nil, errLeadUnknownRequest
	}
	if workerMachine != machineID {
		machine, err := s.registry.TryLock(ctx, tx, workerMachine)
		if errors.Is(err, machines.ErrNoMachine) {
			return nil, errLeadUnknownRequest
		}
		if err != nil {
			return nil, err
		}
		if held, err := s.machineHeld(ctx, tx, machine); err != nil {
			return nil, err
		} else if !held {
			return nil, errLeadMachineAway
		}
	}
	rows, err := readStored(ctx, tx, `WHERE q.id = $1 AND q.machine_id = $2 AND q.agent_id = $3 AND `+visibleRequest+` FOR UPDATE OF q`,
		req.GetRequestId(), workerMachine, workerID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errLeadUnknownRequest
	}
	request := rows[0]
	if !request.open {
		return nil, errLeadRequestClosed
	}
	if !leadAnswerable(request) {
		return nil, leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER,
			"Only the owner answers a question, or a request to change the mode, to widen the sandbox or to read a personal file.")
	}
	allow := decision == linkv1.RequestDecision_REQUEST_DECISION_ALLOW
	if allow {
		if err := s.checkLeadAllow(ctx, tx, leadID, request); err != nil {
			return nil, err
		}
	}
	outcome := webv1.RequestOutcome_REQUEST_OUTCOME_DENIED
	if allow {
		outcome = webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED
	}
	err = s.close(ctx, tx, link.UseFeedRefresh(ctx), request, outcome,
		decisionAnswer(webv1.RequestAnswerer_REQUEST_ANSWERER_LEAD, allow), nil, decisionReply(allow))
	if errors.Is(err, errNotWaiting) {
		return nil, errLeadRequestClosed
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.AnswerWorkerResult{WorkerId: request.agentID, RequestId: request.id, Decision: decision}, nil
}

// checkLeadAllow refuses a lead's allow that the worker's level, the lead's own level or a denying
// rule of the project does not let through. The lead may still deny.
func (s *Service) checkLeadAllow(ctx context.Context, tx *store.Tx, leadID string, request stored) error {
	workerLevel, err := agents.EffectiveLevel(ctx, tx, request.agentID)
	if err != nil {
		return err
	}
	level, err := agents.EffectiveLevel(ctx, tx, leadID)
	if err != nil {
		return err
	}
	rules, err := loadRules(ctx, tx, request.projectID)
	if err != nil {
		return err
	}
	switch judged, err := judgeLeadAllow(request, workerLevel, level, rules); {
	case err != nil:
		return err
	case judged == leadWorkerLevel:
		return leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER,
			"The worker's level no longer allows this request. You may deny it.")
	case judged == leadRuleDenies:
		return leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER,
			"A rule of the project denies this request, so only the owner can allow it. You may deny it.")
	case judged == leadSubjectIncomplete:
		return leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER,
			"The request's subject was shortened, so the rules of the project cannot be tested against it, and only the owner can allow it. You may deny it.")
	case !judged.ok():
		return leadRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER,
			"Your own level would ask before this, so only the owner can allow it. You may deny it.")
	}
	return nil
}
