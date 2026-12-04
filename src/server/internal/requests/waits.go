package requests

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// Waits returns the oldest open request of each of the agents that has one, with the number of its
// open requests and its short text as the website shows it. The Agents part screens the text and
// names who must answer. Issue 1904.
func (s *Service) Waits(ctx context.Context, q machines.Querier, agentIDs []string) (map[string]agents.RequestWait, error) {
	rows, err := q.Query(ctx, `
SELECT DISTINCT ON (agent_id) agent_id, kind, body, action, asked_at, count(*) OVER (PARTITION BY agent_id)
FROM requests WHERE open AND agent_id = ANY ($1)
ORDER BY agent_id, asked_at, id`, agentIDs)
	if err != nil {
		return nil, err
	}
	type openRequest struct {
		AgentID string
		Kind    string
		Body    []byte
		Action  int16
		AskedAt time.Time
		Open    int64
	}
	open, err := pgx.CollectRows(rows, pgx.RowToStructByPos[openRequest])
	if err != nil {
		return nil, err
	}
	waits := make(map[string]agents.RequestWait, len(open))
	for _, request := range open {
		wait := agents.RequestWait{
			Question: request.Kind == questionKind, Action: linkv1.RequestAction(request.Action),
			AskedAt: request.AskedAt, Open: int(request.Open),
		}
		if wait.Question {
			wait.Action = linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED
		}
		wait.Text = waitText(request.Kind, request.Body)
		waits[request.AgentID] = wait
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
