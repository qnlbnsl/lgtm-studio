package requests

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The action "Personal file". Stage 2, part 9, sprint J.
//
// An agent asks the owner for a copy of a file that the owner labelled "Personal", with the tool
// request_personal_file. The request is a permission request of the action PERSONAL_FILE. No
// runner holds it, as no runner holds a question of ask_owner, so it outlives the agent's turn and
// the owner's answer reaches the agent as a message of the server. No standing rule answers the
// action and the request offers none, because ruleAction leaves the action out. The Labels part
// hands an allowed copy to the agent at its next call of the tool.

// The bounds of the request's texts, as the link's PermissionAsked states them.
const (
	personalTitleLimit = 512
	personalPathLimit  = 1024
)

// PersonalFileState is what became of a request of the action "Personal file".
type PersonalFileState int

const (
	// PersonalFileOpen waits for the owner.
	PersonalFileOpen PersonalFileState = iota
	// PersonalFileAllowed is the owner's "Allow once".
	PersonalFileAllowed
	// PersonalFileDenied is the owner's "Deny".
	PersonalFileDenied
	// PersonalFileEnded closed for another reason, such as the end of the agent.
	PersonalFileEnded
	// PersonalFileMissing names no request of the action.
	PersonalFileMissing
)

// AskPersonalFile stores an open request of the action "Personal file" for a path of the agent's
// repository, in the caller's write, which holds the lock of the agent's machine, and returns its
// identifier. The path is checked by the caller.
func (s *Service) AskPersonalFile(ctx context.Context, tx *store.Tx, machineID, agentID, path string) (string, error) {
	var projectID string
	var startID, runID *string
	var turn int64
	err := tx.QueryRow(ctx, `
SELECT project_id, start_id, run_id, coalesce(active_turn, last_turn) FROM agents WHERE id = $1 AND machine_id = $2`,
		agentID, machineID).Scan(&projectID, &startID, &runID, &turn)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (startID == nil || turn <= 0) {
		return "", askRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The agent was not found on this machine.")
	}
	if err != nil {
		return "", err
	}
	body, err := proto.Marshal(personalFileAsked(path))
	if err != nil {
		return "", err
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	item, err := agents.AppendRequestItem(ctx, tx, agentID, turn, id)
	if err != nil {
		return "", err
	}
	run := ""
	if runID != nil {
		run = *runID
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO requests (id, agent_id, project_id, machine_id, start_id, run_id, turn, number, thread_item,
    asked_at, kind, body, action, by_tool)
VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, transaction_timestamp(), $9, $10, $11, true)`,
		id, agentID, projectID, machineID, *startID, run, turn, item, permissionKind, body,
		int16(linkv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE)); err != nil {
		return "", err
	}
	return id, recordRequest(ctx, tx, link.UseFeedRefresh(ctx), id)
}

// personalFileAsked is the body of the request: the path as its one file, and a title that names
// it. A path longer than a request's file may hold is shown in the title alone, which is cut.
func personalFileAsked(path string) *linkv1.PermissionAsked {
	asked := &linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE,
		Title:  "Read the personal file " + path,
	}
	if len(path) <= personalPathLimit {
		asked.Subject = &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{path}}}
	} else {
		asked.Cut = true
	}
	if len(asked.Title) > personalTitleLimit {
		asked.Title = cutText(asked.Title, personalTitleLimit)
		asked.Cut = true
	}
	return asked
}

// cutText cuts a text to at most limit bytes at a whole character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// ReadPersonalFile reads what became of a request of the action "Personal file".
func ReadPersonalFile(ctx context.Context, q machines.Querier, id string) (PersonalFileState, error) {
	var open bool
	var outcome int16
	err := q.QueryRow(ctx, `SELECT open, outcome FROM requests WHERE id = $1 AND action = $2 AND by_tool`,
		id, int16(linkv1.RequestAction_REQUEST_ACTION_PERSONAL_FILE)).Scan(&open, &outcome)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return PersonalFileMissing, nil
	case err != nil:
		return 0, err
	case open:
		return PersonalFileOpen, nil
	}
	switch webv1.RequestOutcome(outcome) {
	case webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED:
		return PersonalFileAllowed, nil
	case webv1.RequestOutcome_REQUEST_OUTCOME_DENIED:
		return PersonalFileDenied, nil
	default:
		return PersonalFileEnded, nil
	}
}

// personalFileAnswerText is the message that tells an agent the owner's answer to its request.
func personalFileAnswerText(permission *linkv1.PermissionAsked, allow bool) string {
	file := "the personal file that you asked for"
	if paths := permission.GetFiles().GetPaths(); len(paths) == 1 {
		file = "the personal file " + paths[0]
	}
	if allow {
		return "The owner allowed a copy of " + file + ". Call request_personal_file with its path again to receive the copy."
	}
	return "The owner denied a copy of " + file + "."
}

// answeredPersonalFile closes a request of the action "Personal file" with the owner's answer and
// tells the agent. No command follows, because no runner holds the request.
func (s *Service) answeredPersonalFile(ctx context.Context, tx *store.Tx, refresh bool, request stored,
	outcome webv1.RequestOutcome, answer *webv1.RequestAnswer,
) error {
	permission, err := request.permission()
	if err != nil {
		return err
	}
	if err := s.close(ctx, tx, refresh, request, outcome, answer, nil, nil); err != nil {
		return err
	}
	if s.tellAgent == nil {
		return nil
	}
	allow := outcome == webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED
	return s.tellAgent(ctx, tx, request.machineID, request.agentID, personalFileAnswerText(permission, allow))
}
