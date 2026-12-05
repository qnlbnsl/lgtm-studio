package teams

import (
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// waitNotice composes the server's fixed notice of a lead's waiting workers, issue 1904. It names
// only requests that the lead may answer. Its first line names the count, and each waiting worker
// follows on a line of its own with the oldest such request and its identifier. Only the request's
// short text comes from a harness, and it passed the client's filter and the Agents part's screen.
// A notice without waiting workers is empty.
func waitNotice(waiting *agents.WaitingWorkers) string {
	if waiting == nil || len(waiting.Workers) == 0 {
		return ""
	}
	count := len(waiting.Workers)
	var text strings.Builder
	if count == 1 {
		text.WriteString("1 of your workers waits for an answer that you can give.")
	} else {
		text.WriteString(strconv.Itoa(count) + " of your workers wait for an answer that you can give.")
	}
	for _, worker := range waiting.Workers {
		wait := worker.Wait
		line := worker.Name + " (" + roleLabel(worker.Role) + ") " + waitPhrase(wait)
		if wait.Text != "" {
			line += ": " + wait.Text
		}
		if !strings.HasSuffix(line, ".") && !strings.HasSuffix(line, "?") && !strings.HasSuffix(line, "!") {
			line += "."
		}
		text.WriteString("\n- " + line + " " + answererSentence(wait.Answerer))
		if wait.ID != "" {
			text.WriteString(" The request is " + wait.ID + ".")
		}
		if wait.Open > 1 {
			text.WriteString(" It has " + strconv.Itoa(wait.Open) + " requests that you can answer.")
		}
	}
	return text.String()
}

// waitPhrase says what a waiting worker asked for.
func waitPhrase(wait agents.RequestWait) string {
	if wait.Question {
		return "asks a question"
	}
	switch wait.Action {
	case linkv1.RequestAction_REQUEST_ACTION_READ:
		return "asks to read files"
	case linkv1.RequestAction_REQUEST_ACTION_EDIT:
		return "asks to change files"
	case linkv1.RequestAction_REQUEST_ACTION_EXECUTE:
		return "asks to run a command"
	case linkv1.RequestAction_REQUEST_ACTION_FETCH:
		return "asks to reach a network host"
	case linkv1.RequestAction_REQUEST_ACTION_TOOL:
		return "asks to call a tool"
	case linkv1.RequestAction_REQUEST_ACTION_MODE:
		return "asks to change its mode"
	case linkv1.RequestAction_REQUEST_ACTION_SANDBOX:
		return "asks to widen its sandbox"
	case linkv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE:
		return "asks to read a personal file"
	default:
		return "asks for a permission"
	}
}

// answererSentence says who must answer a request.
func answererSentence(answerer linkv1.WorkerWaitAnswerer) string {
	if answerer == linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD {
		return "Your level allows you to answer it with answer_worker."
	}
	return "Only the owner can answer it."
}
