package requests

import (
	"context"
	"math"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyRequestAsked stores a request that an agent of the machine waits on, in the write that
// applies the event. The agent's level refuses it, a standing rule answers it, or it stays open for
// the owner. A request that names no active turn of its start is denied at once. A request of an
// agent that is not working or idle in the reported start and run is dropped, because no runner
// of that start waits for its answer.
func (s *Service) ApplyRequestAsked(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	asked := event.GetRequestAsked()
	if asked == nil || asked.GetTurn() > math.MaxInt64 || asked.GetRequest() > math.MaxInt64 {
		return nil
	}
	agent, found, err := agents.ReadRequestAgent(ctx, tx, machineID, asked.GetAgentId(), asked.GetStartId(), asked.GetRunId())
	if err != nil || !found {
		return err
	}
	refresh := link.UseFeedRefresh(ctx)
	number, turn := int64(asked.GetRequest()), int64(asked.GetTurn())
	if asked.TerminalTurnId != nil {
		// The owner typed the turn's prompt in the terminal, and the server numbered the turn. A
		// request of a turn that never opened has no effect, as the turn's other reports have none.
		turn, err = agents.ResolveTerminalTurn(ctx, tx, machineID, agent.ID, agent.StartID, asked.GetRunId(), asked.GetTerminalTurnId())
		if err != nil || turn == 0 {
			return err
		}
	}
	// A runner numbers its requests from 1 in each session, so an open request of the start with
	// the same number belongs to a session that no longer holds it.
	if err := s.closeWhere(ctx, tx, refresh, webv1.RequestOutcome_REQUEST_OUTCOME_AGENT_ENDED,
		`agent_id = $2 AND start_id = $3 AND number = $4`, agent.ID, agent.StartID, number); err != nil {
		return err
	}

	id, err := store.NewID()
	if err != nil {
		return err
	}
	kind, action := questionKind, linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED
	var body []byte
	if permission := asked.GetPermission(); permission != nil {
		kind, action = permissionKind, permission.GetAction()
		body, err = proto.Marshal(permission)
	} else {
		body, err = proto.Marshal(asked.GetQuestion())
	}
	if err != nil {
		return err
	}
	item, err := agents.AppendRequestItem(ctx, tx, agent.ID, turn, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO requests (id, agent_id, project_id, machine_id, start_id, run_id, turn, number, thread_item,
    asked_at, kind, body, action, agent_folder)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, transaction_timestamp(), $10, $11, $12, $13)`,
		id, agent.ID, agent.ProjectID, machineID, agent.StartID, asked.GetRunId(), turn, number, item,
		kind, body, int16(action), agent.Folder); err != nil {
		return err
	}
	request := stored{
		id: id, agentID: agent.ID, projectID: agent.ProjectID, machineID: machineID, startID: agent.StartID,
		number: number, kind: kind, body: body, action: int16(action), agentFolder: agent.Folder, open: true,
	}

	deny := decisionReply(false)
	if agent.ActiveTurn == 0 || agent.ActiveTurn != turn {
		return s.close(ctx, tx, refresh, request, webv1.RequestOutcome_REQUEST_OUTCOME_NO_ACTIVE_TURN, nil, nil, deny)
	}
	permission := asked.GetPermission()
	if permission == nil {
		return recordRequest(ctx, tx, refresh, id)
	}
	if refusedByLevel(permission, agent.Level) {
		return s.close(ctx, tx, refresh, request, webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL,
			decisionAnswer(webv1.RequestAnswerer_REQUEST_ANSWERER_LEVEL, false), nil, deny)
	}
	answered, err := s.answerByRule(ctx, tx, refresh, request, nil)
	if err != nil || answered {
		return err
	}
	// The owner's permission in an import covers a builder's installation, and an import never waits
	// for a second answer. A harness asks here below Automatic review, and Codex also asks at that
	// level when its own reviewer cannot decide. The builder then names the check that did not run.
	if agent.LeadID != "" && installsPackages(permission.GetCommand()) {
		var importing bool
		if err := tx.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id = $1", agent.ProjectID).Scan(&importing); err != nil {
			return err
		}
		if importing {
			return s.close(ctx, tx, refresh, request, webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL,
				decisionAnswer(webv1.RequestAnswerer_REQUEST_ANSWERER_LEVEL, false), nil, deny)
		}
	}
	return recordRequest(ctx, tx, refresh, id)
}

// answerByRule answers an open permission request with the project's rules, when the settings
// let rules answer. With only, it answers only when that new rule matches the request. It reports
// whether a rule answered.
func (s *Service) answerByRule(ctx context.Context, tx *store.Tx, refresh bool, request stored, only *rule) (bool, error) {
	if request.kind != permissionKind || !ruleAction(linkv1.RequestAction(request.action)) {
		return false, nil
	}
	settings, err := ReadSettings(ctx, tx)
	if err != nil || !settings.GetRulesAnswer() {
		return false, err
	}
	subject, err := request.subject()
	if err != nil {
		return false, err
	}
	if only != nil && !only.matches(subject) {
		return false, nil
	}
	// When only is set, storeRule already holds the exclusive lock for this project.
	if only == nil {
		if err := lockRuleAnswers(ctx, tx, request.projectID); err != nil {
			return false, err
		}
	}
	rules, err := loadRules(ctx, tx, request.projectID)
	if err != nil {
		return false, err
	}
	chosen, ok := decide(rules, subject)
	if !ok {
		return false, nil
	}
	outcome := webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE
	decision := linkv1.RequestDecision_REQUEST_DECISION_ALLOW
	if !chosen.allow {
		outcome, decision = webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE, linkv1.RequestDecision_REQUEST_DECISION_DENY
	}
	return true, s.close(ctx, tx, refresh, request, outcome,
		decisionAnswer(webv1.RequestAnswerer_REQUEST_ANSWERER_RULE, chosen.allow), &chosen.id,
		&linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Decision{Decision: decision}})
}

// decisionReply is the command's answer that allows or denies.
func decisionReply(allow bool) *linkv1.AnswerRequest {
	decision := linkv1.RequestDecision_REQUEST_DECISION_DENY
	if allow {
		decision = linkv1.RequestDecision_REQUEST_DECISION_ALLOW
	}
	return &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Decision{Decision: decision}}
}

// decisionAnswer is the record of an allowing or denying answer.
func decisionAnswer(by webv1.RequestAnswerer, allow bool) *webv1.RequestAnswer {
	decision := webv1.RequestDecision_REQUEST_DECISION_DENY
	if allow {
		decision = webv1.RequestDecision_REQUEST_DECISION_ALLOW
	}
	return &webv1.RequestAnswer{By: by, Answer: &webv1.RequestAnswer_Decision{Decision: decision}}
}

// close closes an open request with its outcome, and stores the answer, the rule and the command
// AnswerRequest that carries the reply to the machine. The reply holds only the answer, and close
// names the request in it. Without a reply it only closes the request.
func (s *Service) close(ctx context.Context, tx *store.Tx, refresh bool, request stored, outcome webv1.RequestOutcome,
	answer *webv1.RequestAnswer, ruleID *string, reply *linkv1.AnswerRequest,
) error {
	var answerBytes []byte
	if answer != nil {
		var err error
		if answerBytes, err = proto.Marshal(answer); err != nil {
			return err
		}
	}
	var commandID *string
	if reply != nil {
		command := &linkv1.AnswerRequest{
			AgentId: request.agentID, StartId: request.startID, Request: uint64(request.number), Answer: reply.Answer,
		}
		id, err := s.commands.EnqueueCommand(ctx, tx, request.machineID,
			&linkv1.Command{Action: &linkv1.Command_AnswerRequest{AnswerRequest: command}}, answerCommandTTL)
		if err != nil {
			return err
		}
		commandID = &id
	}
	tag, err := tx.Exec(ctx, `
UPDATE requests SET open = false, outcome = $2, closed_at = transaction_timestamp(), answer = $3, rule_id = $4,
    command_id = $5
WHERE id = $1 AND open`, request.id, int16(outcome), answerBytes, ruleID, commandID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotWaiting
	}
	return recordRequest(ctx, tx, refresh, request.id)
}
