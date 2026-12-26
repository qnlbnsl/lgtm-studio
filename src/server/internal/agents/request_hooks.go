package agents

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// StartEndedForModeChange identifies a writer release that continues the same session.
const StartEndedForModeChange = "mode_change"

// RequestHooks are the calls of the Requests part that the Agents part makes inside its own
// writes. Each field is optional. A hook runs in the caller's transaction, under the lock of the
// agent's machine, and its error rolls the write back.
type RequestHooks struct {
	CloseRecovery func(context.Context, *store.Tx, string) error
	AskOwner      func(context.Context, *store.Tx, string, string, *linkv1.AskOwnerRequest) (*linkv1.AskOwnerResult, error)
	// TurnEnded runs in the write that applies TurnEnded, before a waiting message begins the next
	// turn. It closes the open requests of the start's turn as "turn ended".
	TurnEnded func(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error
	// StartEnded retires requests held by the writer. The reason is the failure reason,
	// an empty string for a stop, or StartEndedForModeChange for a writer handoff.
	StartEnded func(ctx context.Context, tx *store.Tx, agentID, startID, reason string) error
	// StartAdopted runs when the inventory of a restarted runner adopts a kept start. The open
	// numbers are the requests that still wait in its keeper. The hook keeps them open and closes
	// the start's other open requests as "runner restarted".
	StartAdopted func(ctx context.Context, tx *store.Tx, agentID, startID string, open []uint64) error
	// Waiting reports whether the agent has an open request, or one that closed after since. The
	// stall sweep skips a worker that waits, and a worker whose wait ended within its stall.
	Waiting func(ctx context.Context, tx *store.Tx, agentID string, since time.Time) (bool, error)
	// AutomaticRefusal checks who refused the last permission of a cancelled turn.
	AutomaticRefusal func(context.Context, *store.Tx, string, int64) (bool, error)
	// WorkerLevel returns the worker level of the permission settings, which a worker gets when its
	// lead names no level. The lead's effective level caps it.
	WorkerLevel func(ctx context.Context, tx *store.Tx) (webv1.PermissionLevel, error)
	// Waits returns the open requests of each of the agents that has one, oldest first, with who
	// may answer each. list_workers, read_worker and the wait notices read it. Issue 1904.
	Waits func(ctx context.Context, q machines.Querier, agentIDs []string) (map[string][]RequestWait, error)
}

// RegisterRequestHooks installs the hooks of the Requests part. Call it once, before the server
// serves.
func (s *Service) RegisterRequestHooks(hooks RequestHooks) {
	s.requests = hooks
}

// requestTurnEnded passes the end of a turn to the Requests part.
func (s *Service) requestTurnEnded(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error {
	if s.requests.TurnEnded == nil {
		return nil
	}
	return s.requests.TurnEnded(ctx, tx, agentID, startID, turn)
}

// requestStartEnded passes the end of an agent's start to the Requests part.
func (s *Service) requestStartEnded(ctx context.Context, tx *store.Tx, agentID, startID, reason string) error {
	if s.requests.StartEnded == nil || startID == "" {
		return nil
	}
	return s.requests.StartEnded(ctx, tx, agentID, startID, reason)
}

// closeRestartQuestions ends the wait for an owner answer if recovery could
// not resume the saved conversation. The old start still identifies it.
func (s *Service) closeRestartQuestions(ctx context.Context, tx *store.Tx, agentID string) error {
	if s.requests.StartEnded == nil {
		return nil
	}
	var startID string
	if err := tx.QueryRow(ctx, "SELECT coalesce(start_id, '') FROM agents WHERE id = $1", agentID).Scan(&startID); err != nil {
		return err
	}
	return s.requestStartEnded(ctx, tx, agentID, startID, "agent_ended")
}

// keepAdoptedRequests passes a kept start that the inventory adopted to the Requests part, with
// the numbers of the requests that still wait in its keeper. reconcileAgentStarts calls it for
// each adopted start.
func (s *Service) keepAdoptedRequests(ctx context.Context, tx *store.Tx, agentID, startID string, open []uint64) error {
	if s.requests.StartAdopted == nil {
		return nil
	}
	return s.requests.StartAdopted(ctx, tx, agentID, startID, open)
}

// requestWaiting reports whether the agent waits for an open request, or waited for one that
// closed after since.
func (s *Service) requestWaiting(ctx context.Context, tx *store.Tx, agentID string, since time.Time) (bool, error) {
	if s.requests.Waiting == nil {
		return false, nil
	}
	return s.requests.Waiting(ctx, tx, agentID, since)
}

// defaultWorkerLevel returns the level of a worker whose lead names none: the settings' worker
// level, or automatic review without settings. The caller caps it by the lead's level.
func (s *Service) defaultWorkerLevel(ctx context.Context, tx *store.Tx) (webv1.PermissionLevel, error) {
	if s.requests.WorkerLevel == nil {
		return webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, nil
	}
	level, err := s.requests.WorkerLevel(ctx, tx)
	if err != nil {
		return 0, err
	}
	if !validPermissionLevel(level) {
		return webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, nil
	}
	return level, nil
}

// RequestAgent is what the Requests part reads of the agent that asks.
type RequestAgent struct {
	ID, ProjectID, MachineID, StartID string
	// LeadID is the lead that started a worker. It is empty for a lead.
	LeadID string
	// ActiveTurn is the agent's active turn, or zero when no turn is active.
	ActiveTurn int64
	// Level is the agent's effective level, which judges its requests.
	Level webv1.PermissionLevel
	// Folder is the folder that a folder rule is relative to: a worker's worktree, the worktree of
	// a lead that has one, or the project's checkout. A worker in its lead's checkout has its
	// lead's folder. It is empty when the folder is not known yet.
	Folder string
}

// ReadRequestAgent reads the agent of a request that the start and run of the machine reported.
// It returns false when the agent does not exist, is not working or idle, or the start or the run
// is not the agent's current one.
func ReadRequestAgent(ctx context.Context, q machines.Querier, machineID, agentID, startID, runID string) (RequestAgent, bool, error) {
	agent := RequestAgent{ID: agentID, MachineID: machineID, StartID: startID}
	var leadID, folder *string
	var activeTurn *int64
	err := q.QueryRow(ctx, `
SELECT a.project_id, CASE WHEN a.role IN ('explorer', 'builder', 'test_writer', 'reviewer', 'team_lead') THEN a.started_by_agent_id END, a.active_turn,
    coalesce(a.worktree_path,
        CASE WHEN a.role <> 'lead' AND a.branch IS NULL THEN l.worktree_path END,
        CASE WHEN a.branch IS NULL AND (a.role = 'lead' OR l.branch IS NULL) THEN f.resolved_path END)
FROM agents AS a
LEFT JOIN agents AS l ON a.role <> 'lead' AND l.id = a.started_by_agent_id
LEFT JOIN projects AS p ON p.id = a.project_id
LEFT JOIN repository_folders AS f ON f.id = coalesce(a.checkout_folder_id, p.folder_id) AND f.machine_id = a.machine_id
WHERE a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4 AND a.state IN ('working', 'idle')`,
		agentID, machineID, startID, runID).Scan(&agent.ProjectID, &leadID, &activeTurn, &folder)
	if errors.Is(err, pgx.ErrNoRows) {
		return RequestAgent{}, false, nil
	}
	if err != nil {
		return RequestAgent{}, false, err
	}
	if leadID != nil {
		agent.LeadID = *leadID
	}
	if activeTurn != nil {
		agent.ActiveTurn = *activeTurn
	}
	if folder != nil {
		agent.Folder = *folder
	}
	if agent.Level, err = EffectiveLevel(ctx, q, agentID); err != nil {
		return RequestAgent{}, false, err
	}
	return agent, true, nil
}

// AppendRequestItem adds the card of a request at the end of the agent's thread, in the turn in
// which the agent asked, and returns the item's number. Its content comes from the Requests part.
// The caller holds the lock of the agent's machine.
func AppendRequestItem(ctx context.Context, tx *store.Tx, agentID string, turn int64, requestID string) (int64, error) {
	var number, revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, request_id)
SELECT id, last_item_number, $2, clock_timestamp(), thread_revision, 'request', $3 FROM next
RETURNING number, revision`, agentID, turn, requestID).Scan(&number, &revision)
	if err != nil {
		return 0, err
	}
	key := strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10)
	return number, recordLeadReference(tx, link.UseFeedRefresh(ctx), threadTopic, agentID, key)
}

// startEnded runs when an agent becomes failed or stopped. A level that waits for SetLevel becomes
// the stored level for the next start, and the Requests part closes the start's open requests. A
// stopped agent passes no reason.
func (s *Service) startEnded(ctx context.Context, tx *store.Tx, agentID, state, reason string) error {
	if err := storeRequestedLevel(ctx, tx, agentID); err != nil {
		return err
	}
	if s.requests.StartEnded == nil {
		return nil
	}
	var startID *string
	if err := tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id = $1", agentID).Scan(&startID); err != nil || startID == nil {
		return err
	}
	if state != "failed" {
		reason = ""
	}
	return s.requestStartEnded(ctx, tx, agentID, *startID, reason)
}
