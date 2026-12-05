package requests

import (
	"context"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// Waits returns the open requests of each of the agents that has one, oldest first, with the
// short text that the website shows and who may answer each: the worker's lead when its own level
// lets it allow the request (see leadMayAllow), and the owner otherwise. The Agents part screens
// the text and counts the requests. Issue 1904.
func (s *Service) Waits(ctx context.Context, q machines.Querier, agentIDs []string) (map[string][]agents.RequestWait, error) {
	rows, err := readStored(ctx, q, `WHERE q.open AND q.agent_id = ANY ($1) ORDER BY q.agent_id, q.asked_at, q.id`, agentIDs)
	if err != nil {
		return nil, err
	}
	answerers := newLeadAnswerers()
	waits := make(map[string][]agents.RequestWait, len(rows))
	for _, request := range rows {
		wait := agents.RequestWait{
			ID: request.id, Question: request.kind == questionKind, Action: linkv1.RequestAction(request.action),
			AskedAt: request.askedAt, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER,
		}
		if wait.Question {
			wait.Action = linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED
		}
		wait.Text = waitText(request.kind, request.body)
		allow, err := answerers.mayAllow(ctx, q, request)
		if err != nil {
			return nil, err
		}
		if allow.ok() {
			wait.Answerer = linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
		}
		waits[request.agentID] = append(waits[request.agentID], wait)
	}
	return waits, nil
}

// waitText is the title of a request as the website's list of requests shows it: a permission's
// title; for a form of one question its header or text; otherwise the form's message, or its first
// question's text. A body that does not decode has no text.
func waitText(kind string, body []byte) string {
	if kind != questionKind {
		var permission linkv1.PermissionAsked
		if proto.Unmarshal(body, &permission) != nil {
			return ""
		}
		return permission.GetTitle()
	}
	var question linkv1.QuestionAsked
	if proto.Unmarshal(body, &question) != nil {
		return ""
	}
	questions, message := question.GetQuestions(), question.GetMessage()
	var first *linkv1.Question
	if len(questions) > 0 {
		first = questions[0]
	}
	if len(questions) == 1 {
		if text := firstNonEmpty(first.GetHeader(), first.GetText()); text != "" {
			return text
		}
	} else if message != "" {
		return message
	}
	return firstNonEmpty(first.GetText(), message)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
