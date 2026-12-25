package requests

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// requestID matches the server's identifiers, which are UUIDs of version 7.
var requestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// maxAnswerText bounds the owner's own text of one answer of a question.
const maxAnswerText = 4096

// AnswerRequest answers one open request, as the contract describes. In one write it stores the
// answer and the command AnswerRequest, and with a rule option it stores the rule and answers the
// project's other open requests that the new rule matches.
func (s *Service) AnswerRequest(ctx context.Context, req *connect.Request[webv1.AnswerRequestRequest]) (*connect.Response[webv1.AnswerRequestResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	// An empty key would opt out of Store receipt validation.
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	response, err := s.answer(ctx, keys[0], req.Msg)
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(response), nil
}

// answer runs the keyed write of AnswerRequest.
func (s *Service) answer(ctx context.Context, key string, msg *webv1.AnswerRequestRequest) (*webv1.AnswerRequestResponse, error) {
	if !requestID.MatchString(msg.GetRequestId()) {
		return nil, errInvalidID
	}
	if !answerShape(msg) {
		return nil, errNotOffered
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return nil, errInternal
	}
	const version = 1
	receipt := store.Request{
		Key: key, Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceAnswerRequestProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		record, err := s.answerInWrite(ctx, tx, msg)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&webv1.AnswerRequestResponse{Request: record})
	})
	if err != nil {
		return nil, err
	}
	response := new(webv1.AnswerRequestResponse)
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, errInternal
	}
	return response, nil
}

// answerShape checks the parts of an answer that do not depend on the request: exactly one
// answer, a decision that allows or denies, and a rule option only with a decision.
func answerShape(msg *webv1.AnswerRequestRequest) bool {
	switch answer := msg.GetAnswer().(type) {
	case *webv1.AnswerRequestRequest_Decision:
		return answer.Decision == webv1.RequestDecision_REQUEST_DECISION_ALLOW ||
			answer.Decision == webv1.RequestDecision_REQUEST_DECISION_DENY
	case *webv1.AnswerRequestRequest_Choice:
		return msg.RuleOption == nil
	case *webv1.AnswerRequestRequest_Answers:
		return msg.RuleOption == nil && answer.Answers != nil
	case *webv1.AnswerRequestRequest_Accept:
		// "Accept" answers with a recommendation or records a grant. Stage 2, part 9, sprint I.
		return msg.RuleOption == nil && answer.Accept
	default:
		return false
	}
}

// answerInWrite answers the request under the lock of its machine.
func (s *Service) answerInWrite(ctx context.Context, tx *store.Tx, msg *webv1.AnswerRequestRequest) (*webv1.Request, error) {
	var machineID string
	err := tx.QueryRow(ctx, `SELECT machine_id FROM requests WHERE id = $1`, msg.GetRequestId()).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRequest
	}
	if err != nil {
		return nil, err
	}
	machine, lockErr := s.registry.Lock(ctx, tx, machineID)
	if lockErr != nil && !errors.Is(lockErr, machines.ErrNoMachine) {
		return nil, lockErr
	}
	rows, err := readStored(ctx, tx, `WHERE q.id = $1 FOR UPDATE OF q`, msg.GetRequestId())
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errNoRequest
	}
	request := rows[0]
	if !request.open {
		return nil, errNotWaiting
	}
	// A scope choice that was asked too early keeps its place until the discovery has its results.
	if request.byTool && request.kind == questionKind {
		question, err := request.question()
		if err != nil {
			return nil, err
		}
		if kind := question.ImportChoice; kind == "products" || kind == "environment" {
			if d, err := importscope.ReadDiscovery(ctx, tx, request.projectID); err != nil {
				return nil, err
			} else if !d.Settled {
				return nil, errDiscoveryOpen
			}
		}
	}
	if lockErr != nil {
		return nil, errOffline
	}
	// The answer to a question of ask_owner is a message, which waits while the machine is not
	// connected. Every other answer is a command that the runner holds.
	if !request.byTool {
		held, err := s.machineHeld(ctx, tx, machine)
		if err != nil {
			return nil, err
		}
		if !held {
			return nil, errOffline
		}
	}
	level, err := agents.EffectiveLevel(ctx, tx, request.agentID)
	if err != nil {
		return nil, err
	}
	outcome, answer, reply, option, err := judgeAnswer(request, msg, level)
	if err != nil {
		return nil, err
	}

	refresh := link.UseFeedRefresh(ctx)
	if request.byTool {
		if err := s.answeredByTool(ctx, tx, refresh, request, outcome, answer, msg); err != nil {
			return nil, err
		}
		record, found, err := readOne(ctx, tx, request.id)
		if err == nil && !found {
			err = errNoRequest
		}
		return record, err
	}
	var made *rule
	if option != nil {
		r := ruleFromMatch(option.GetMatch(), msg.GetDecision() == webv1.RequestDecision_REQUEST_DECISION_ALLOW)
		if r.id, err = s.storeRule(ctx, tx, request, r); err != nil {
			return nil, err
		}
		made = &r
	}
	var ruleID *string
	if made != nil {
		ruleID = &made.id
	}
	if err := s.close(ctx, tx, refresh, request, outcome, answer, ruleID, reply); err != nil {
		return nil, err
	}
	if made != nil {
		if err := s.answerOthers(ctx, tx, refresh, request, *made); err != nil {
			return nil, err
		}
	}
	record, found, err := readOne(ctx, tx, request.id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errNoRequest
	}
	return record, nil
}

// machineHeld reports whether the machine is approved and its stream is held.
func (s *Service) machineHeld(ctx context.Context, tx *store.Tx, machine machines.Machine) (bool, error) {
	if s.commands == nil || machine.Approval != machines.ApprovalApproved {
		return false, nil
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	return presence[machine.ID].Held, err
}

// judgeAnswer checks the answer against what the request offers, and returns the request's
// outcome, the record of the answer, the reply for the runner, and the rule option to store.
//   - A permission request other than Mode takes a decision. Allow is refused when the agent's
//     level now refuses the request, so that an answer never gives an agent more than its level.
//   - A Mode request takes one of its choices, never one that allows a mode above the agent's
//     effective level, or a decision to deny.
//   - A question takes one answer for each question, within its options.
//   - A rule option is taken only with a decision, and only among the request's options. The
//     request then closes as allowed or denied by the rule that the answer makes.
func judgeAnswer(request stored, msg *webv1.AnswerRequestRequest, level webv1.PermissionLevel) (
	webv1.RequestOutcome, *webv1.RequestAnswer, *linkv1.AnswerRequest, *webv1.RuleOption, error,
) {
	owner := webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER
	if request.kind == questionKind {
		question, err := request.question()
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if msg.GetAccept() {
			if !request.acceptable() {
				return 0, nil, nil, nil, errNotOffered
			}
			return webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED,
				&webv1.RequestAnswer{By: owner, Answer: &webv1.RequestAnswer_Accepted{Accepted: true}}, nil, nil, nil
		}
		answers := msg.GetAnswers()
		if answers == nil || !validAnswers(question, answers) {
			return 0, nil, nil, nil, errNotOffered
		}
		reply := &linkv1.QuestionAnswers{}
		for _, a := range answers.GetAnswers() {
			reply.Answers = append(reply.Answers, &linkv1.QuestionAnswer{Options: a.GetOptions(), Text: a.Text})
		}
		return webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED,
			&webv1.RequestAnswer{By: owner, Answer: &webv1.RequestAnswer_Answers{Answers: answers}},
			&linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Answers{Answers: reply}}, nil, nil
	}
	permission, err := request.permission()
	if err != nil {
		return 0, nil, nil, nil, err
	}
	mode := permission.GetAction() == linkv1.RequestAction_REQUEST_ACTION_MODE
	switch answer := msg.GetAnswer().(type) {
	case *webv1.AnswerRequestRequest_Choice:
		if !mode {
			return 0, nil, nil, nil, errNotOffered
		}
		for _, choice := range permission.GetChoices() {
			if choice.GetId() != answer.Choice {
				continue
			}
			if choice.GetAllows() && !choiceWithin(choice, level) {
				return 0, nil, nil, nil, errNotOffered
			}
			return webv1.RequestOutcome_REQUEST_OUTCOME_CHOSEN,
				&webv1.RequestAnswer{By: owner, Answer: &webv1.RequestAnswer_Choice{Choice: answer.Choice}},
				&linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Choice{Choice: answer.Choice}}, nil, nil
		}
		return 0, nil, nil, nil, errNotOffered
	case *webv1.AnswerRequestRequest_Decision:
		allow := answer.Decision == webv1.RequestDecision_REQUEST_DECISION_ALLOW
		if allow && (mode || refusedByLevel(permission, level)) {
			return 0, nil, nil, nil, errNotOffered
		}
		var option *webv1.RuleOption
		if msg.RuleOption != nil {
			for _, offered := range ruleOptions(permissionSubject(permission, request.agentFolder)) {
				if offered.GetId() == msg.GetRuleOption() {
					option = offered
				}
			}
			if option == nil {
				return 0, nil, nil, nil, errNotOffered
			}
		}
		// The contract's ALLOWED and DENIED are the owner's answers once. An answer "always for this
		// project" stores a rule, and its request closes by that rule, answered by the owner (issue 1887).
		outcome := webv1.RequestOutcome_REQUEST_OUTCOME_DENIED
		switch {
		case allow && option != nil:
			outcome = webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE
		case allow:
			outcome = webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED
		case option != nil:
			outcome = webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE
		}
		return outcome, decisionAnswer(owner, allow), decisionReply(allow), option, nil
	default:
		return 0, nil, nil, nil, errNotOffered
	}
}

// validAnswers checks the answers of a form: one for each question, chosen options that the
// question offers without repeats, at most one option unless the question takes several, text only
// where the question takes the owner's own text or has no options, and something in each answer. The
// products checklist of an import takes selected options or the explicit none.
func validAnswers(question *linkv1.QuestionAsked, answers *webv1.QuestionAnswers) bool {
	if len(answers.GetAnswers()) != len(question.GetQuestions()) {
		return false
	}
	for i, q := range question.GetQuestions() {
		a := answers.GetAnswers()[i]
		seen := make(map[uint32]bool, len(a.GetOptions()))
		for _, option := range a.GetOptions() {
			if int(option) >= len(q.GetOptions()) || seen[option] {
				return false
			}
			seen[option] = true
		}
		if len(a.GetOptions()) > 1 && !q.GetMultiple() {
			return false
		}
		if a.Text != nil {
			text := a.GetText()
			if !q.GetOwnText() && len(q.GetOptions()) > 0 {
				return false
			}
			if len(text) > maxAnswerText || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
				return false
			}
		}
		if question.GetImportChoice() == "products" {
			// The later steps follow the selected products, so a text alone leaves the checklist open.
			if a.GetNone() == (len(a.GetOptions()) > 0) {
				return false
			}
			continue
		}
		if a.GetNone() || len(a.GetOptions()) == 0 && strings.TrimSpace(a.GetText()) == "" {
			return false
		}
	}
	return true
}

// storeRule stores a rule of the request's project, made from its answer, and returns its
// identifier. A rule that the project already has is not stored twice.
func (s *Service) storeRule(ctx context.Context, tx *store.Tx, request stored, r rule) (string, error) {
	if err := lockRuleChanges(ctx, tx, request.projectID); err != nil {
		return "", err
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `
INSERT INTO permission_rules (id, project_id, allow, action, match_kind, match_text, tool_server, created_at, from_request_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, transaction_timestamp(), $8)
ON CONFLICT (project_id, allow, action, match_kind, match_text, tool_server) WHERE removed_at IS NULL
DO NOTHING
RETURNING id`, id, request.projectID, r.allow, int16(r.action), r.kind, r.text, r.toolServer, request.id).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
SELECT id FROM permission_rules
WHERE project_id = $1 AND allow = $2 AND action = $3 AND match_kind = $4
    AND match_text = $5 AND tool_server = $6 AND removed_at IS NULL`,
			request.projectID, r.allow, int16(r.action), r.kind, r.text, r.toolServer).Scan(&id)
		return id, err
	}
	if err != nil {
		return "", err
	}
	return id, tx.RecordOnce(store.ChangeRef{Topic: rulesTopic, Scope: request.projectID, Key: id, Change: store.Saved})
}

// answerOthers answers, with the project's rules, every other open request of the project on the
// same machine that the new rule matches. A request that the agent's level now refuses stays open,
// so that a rule never gives an agent more than its level.
func (s *Service) answerOthers(ctx context.Context, tx *store.Tx, refresh bool, answered stored, made rule) error {
	others, err := readStored(ctx, tx, `
WHERE q.open AND q.project_id = $1 AND q.machine_id = $2 AND q.kind = $3 AND q.action = $4 AND q.id <> $5
ORDER BY q.asked_at, q.id FOR UPDATE OF q`,
		answered.projectID, answered.machineID, permissionKind, int16(made.action), answered.id)
	if err != nil {
		return err
	}
	for _, other := range others {
		permission, err := other.permission()
		if err != nil {
			return err
		}
		level, err := agents.EffectiveLevel(ctx, tx, other.agentID)
		if err != nil {
			return err
		}
		if refusedByLevel(permission, level) {
			continue
		}
		if _, err := s.answerByRule(ctx, tx, refresh, other, &made); err != nil {
			return err
		}
	}
	return nil
}
