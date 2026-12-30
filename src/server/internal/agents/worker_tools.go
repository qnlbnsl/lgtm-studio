package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errWorkerBusy = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_BUSY,
		"The worker is starting or stopping, or eight of its messages have not reached it yet.")
	errWorkerMessage = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"The message is blank, is not valid text, or is longer than 32,768 bytes.")
)

// CheckToolCaller checks the caller of one of LGTM Studio's tools against its record: it is an
// agent of the machine, and it is working, because a tool is called inside a turn. A caller that
// breaks a rule returns a *WorkerRefusal. The Workflow part checked its authority before.
func CheckToolCaller(ctx context.Context, q machines.Querier, machineID, agentID string) error {
	var state string
	err := q.QueryRow(ctx, "SELECT state FROM agents WHERE id = $1 AND machine_id = $2",
		agentID, machineID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return errToolAgentUnknown
	}
	if err != nil {
		return err
	}
	if state != "working" {
		return errWorkerNotWorking
	}
	return nil
}

type continuationContextKey struct{}

func WithModelContinuation(ctx context.Context, b *webv1.ModelContinuationBinding) context.Context {
	return context.WithValue(ctx, continuationContextKey{}, b)
}

func ModelContinuation(ctx context.Context) *webv1.ModelContinuationBinding {
	b, _ := ctx.Value(continuationContextKey{}).(*webv1.ModelContinuationBinding)
	return b
}

// DeliverAssignment is only called after assigning a claimed task in the
// same transaction. The board owns both the handoff and its delivery.
func (s *Service) DeliverAssignment(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, taskID, text string) (DeliveredMessage, error) {
	if s.WorkerBoard == nil {
		return DeliveredMessage{}, errWorkerMessage
	}
	if _, err := WorkerOf(ctx, tx, leadID, workerID); err != nil {
		return DeliveredMessage{}, err
	}
	if len(text) > 8192 {
		text = "Use read_task for the complete assignment. Task " + taskID
	}
	req := &linkv1.PostRequest{ToAgentIds: []string{workerID}, Kind: linkv1.PostKind_POST_KIND_HANDOFF, ActionRequired: true, TaskId: &taskID, Text: text}
	if b := ModelContinuation(ctx); b != nil {
		req.Continuations = []*webv1.ModelContinuationBinding{b}
	}
	result, err := s.WorkerBoard.AssignmentPost(ctx, tx, leadID, req)
	if err != nil {
		return DeliveredMessage{}, err
	}
	var d DeliveredMessage
	for _, out := range result.WakeOutcomes {
		if out.Refusal != 0 {
			return d, modelpolicy.ErrAssignment
		}
		d.Validation = out.Validation
	}
	err = tx.QueryRow(ctx, "SELECT number,turn FROM thread_items WHERE agent_id=$1 AND post_id=$2", workerID, result.PostId).Scan(&d.Item, &d.Turn)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errWorkerBusy
	}
	return d, err
}

var errProjectUnknown = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT,
	"The project does not exist, or it is not a work or import project.")

// StopProject asks the stop of a work or import project's lead and of every living worker of the project,
// as the owner's StopAgent does for each, for the repository agent's tool stop_project. The
// Teams part checks first that the caller is the repository agent of the project's repository. A
// project on another machine than the caller's is locked here, after the caller's machine. An
// agent that has already ended is left as it is, so a project whose agents all ended is stopped
// without a change. A project that does not exist, or a repository project, returns a
// *WorkerRefusal of the kind unknown project.
func (s *Service) StopProject(ctx context.Context, tx *store.Tx, projectID string) error {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1 AND kind IS DISTINCT FROM 'repository'", projectID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errProjectUnknown
	}
	if err != nil {
		return err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	// The lead comes first, then its workers in the order they were started.
	rows, err := tx.Query(ctx, `
SELECT machine_id, id, start_id, state, active_turn FROM agents
WHERE project_id = $1 AND (state NOT IN ('stopped', 'failed') OR resume_mark IS NOT NULL)
ORDER BY role <> 'lead', id`, projectID)
	if err != nil {
		return err
	}
	type placedAgent struct {
		machineID string
		actionLead
	}
	living, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (placedAgent, error) {
		var target placedAgent
		err := row.Scan(&target.machineID, &target.agentID, &target.startID, &target.state, &target.activeTurn)
		return target, err
	})
	if err != nil {
		return err
	}
	for _, target := range living {
		on := machine
		if target.machineID != machineID {
			on, err = s.registry.TryLock(ctx, tx, target.machineID)
			if err != nil {
				return err
			}
			// The agent could have settled while the lead's machine was being locked.
			if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1", target.agentID).
				Scan(&target.startID, &target.state, &target.activeTurn); err != nil {
				return err
			}
		}
		if err := s.stopAgent(ctx, tx, on, target.actionLead); err != nil && !errors.Is(err, errActionEnded) {
			return err
		}
	}
	if s.CancelImportMap != nil {
		return s.CancelImportMap(ctx, tx, projectID)
	}
	return nil
}

var (
	errToolAgentUnknown = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"The calling agent is not an agent of this machine with LGTM Studio's tools.")
	errToolAgentNotWorking = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING,
		"A tool works only during the agent's turn.")
	errChatBoardReadOnly = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"Chats can read the board. Repository chats can also post to a project lead with to_project_id.")
)

// CheckToolAgent checks the caller of a general tool. Project chats can only
// read the board, and global chats have no Studio tools.
func CheckToolAgent(ctx context.Context, q machines.Querier, machineID, agentID string) (string, error) {
	return checkToolAgent(ctx, q, machineID, agentID, nil)
}

// CheckBoardAgent allows scoped chat reads and repository chat posts to a project lead.
// A chat has no team and cannot act as a worker or its lead.
func CheckBoardAgent(ctx context.Context, q machines.Querier, machineID string, req *linkv1.CallToolRequest) (string, error) {
	return checkToolAgent(ctx, q, machineID, req.GetAgentId(), req)
}

func checkToolAgent(ctx context.Context, q machines.Querier, machineID, agentID string, board *linkv1.CallToolRequest) (string, error) {
	var role, state string
	err := q.QueryRow(ctx, "SELECT role, state FROM agents WHERE id = $1 AND machine_id = $2",
		agentID, machineID).Scan(&role, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errToolAgentUnknown
	}
	if err != nil {
		return "", err
	}
	switch role {
	case "lead", roleTeamLead, "builder", "test_writer", "reviewer":
	case roleRepositoryChat, roleProjectChat:
		if (role == roleProjectChat || board != nil) && board.GetListTasks() == nil &&
			board.GetReadTask() == nil && board.GetReadPosts() == nil &&
			!(role == roleRepositoryChat && board.GetPost().GetToProjectId() != "") {
			return "", errChatBoardReadOnly
		}
	default:
		return "", errToolAgentUnknown
	}
	if state != "working" {
		return "", errToolAgentNotWorking
	}
	if role == roleProjectChat || role == roleRepositoryChat {
		// Some board queries treat an empty project identifier as unscoped.
		// Check the parent before any tool can use it.
		var active bool
		err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM agents a JOIN projects p ON p.id = a.project_id
    WHERE a.id = $1 AND a.chat_id IS NOT NULL AND NOT a.chat_retired AND p.id <> ''
        AND p.machine_id = a.machine_id AND p.lead_agent_id = a.started_by_agent_id
        AND NOT p.archived AND NOT p.deleted
        AND (p.kind IS NOT DISTINCT FROM 'repository') = (a.role = 'repository_chat')
)`, agentID).Scan(&active)
		if err != nil {
			return "", err
		}
		if !active {
			return "", errToolAgentUnknown
		}
	}
	return role, nil
}

// CannotReceive reports whether DeliverMessage refused a message because the agent cannot receive
// one now: it has ended, it is starting or stopping, eight earlier messages wait, or it does not
// exist. These refusals come before anything is written, so the caller's write stays usable.
func CannotReceive(err error) bool {
	return errors.Is(err, errChatPromoting) || errors.Is(err, errActionEnded) || errors.Is(err, errActionStarting) || errors.Is(err, errActionStopping) ||
		errors.Is(err, errActionMessagesWaiting) || errors.Is(err, errActionNoAgent) || errors.Is(err, errModeChanging) ||
		errors.Is(err, errUsageHeld)
}

// WakeAgent delivers a board action to its recipient as a message
// from the post's author: from an agent when authorID names one, and from the owner otherwise. It
// steers a working agent's turn and begins a turn of an idle agent. The wake follows survival's
// rules for messages: it joins the agent's queue of notices behind any earlier message, and when
// the agent cannot receive it now, or its machine is not connected, it waits there and leaves once
// the agent can receive it, as a notice does. WakeAgent returns true when the message left in this
// write, and false when it waits or the machine has no such agent. The caller's write holds the
// machine's lock. The message's thread item keeps postID, so the website links the message to its
// post.
func (s *Service) WakeAgent(ctx context.Context, tx *store.Tx, machineID, agentID, authorID, postID, text string) (bool, error) {
	if authorID != "" && postID == "" {
		return false, errMessageInvalid
	}
	if !validMessageText(text) || (authorID != "" && !leadReportID.MatchString(authorID)) {
		return false, errMessageInvalid
	}
	if postID != "" {
		if s.WorkerBoard == nil {
			return false, errMessageInvalid
		}
		allowed, err := board.PendingDelivery(ctx, tx, postID, agentID)
		if err != nil || !allowed {
			return false, err
		}
		var matches bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts p WHERE p.id=$1 AND coalesce(p.author_agent_id,'')=$2
            AND NOT EXISTS(SELECT 1 FROM thread_items WHERE agent_id=$3 AND post_id=$1)
            AND NOT EXISTS(SELECT 1 FROM agent_waiting_notices WHERE lead_id=$3 AND post_id=$1))`, postID, authorID, agentID).Scan(&matches); err != nil || !matches {
			return false, err
		}
	}
	return s.enqueueWake(ctx, tx, machineID, agentID, authorID, postID, text)
}

// enqueueWake is the transport for a verified board delivery or owner feedback.
func (s *Service) enqueueWake(ctx context.Context, tx *store.Tx, machineID, agentID, authorID, postID, text string) (bool, error) {
	if postID != "" {
		if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id=$1", agentID).Scan(&machineID); errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	// Never wait on a second machine under the sender or model lock.
	// Busy recipients are dispatched by their own sweep.
	lockErr := tx.Savepoint(ctx, func(child *store.Tx) error { _, e := s.registry.TryLock(ctx, child, machineID); return e })
	if errors.Is(lockErr, machines.ErrNoMachine) {
		return false, nil
	}
	var busy *store.Error
	if lockErr != nil && !(errors.As(lockErr, &busy) && busy.SQLState == "55P03") {
		return false, lockErr
	}
	locked := lockErr == nil
	if s.modelPolicy != nil && postID != "" {
		out, err := s.modelPolicy.StoredWake(ctx, tx, postID, agentID)
		if err != nil {
			return false, err
		}
		if out.Refusal != 0 {
			return false, nil
		}
	}
	origin, author := "owner", (*string)(nil)
	if authorID != "" {
		origin, author = "agent", &authorID
	}
	var id int64
	err := tx.QueryRow(ctx, `
INSERT INTO agent_waiting_notices (machine_id, lead_id, worker_id, origin, text, post_id)
SELECT $1, $2, $3, $4, $5, NULLIF($6, '')
WHERE EXISTS (SELECT FROM agents WHERE id = $2 AND machine_id = $1)
RETURNING id`, machineID, agentID, author, origin, text, postID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !locked {
		return false, nil
	}
	return s.dispatchWaitingNotices(ctx, tx, machineID, agentID, id)
}
