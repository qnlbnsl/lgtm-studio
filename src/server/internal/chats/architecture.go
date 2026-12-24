package chats

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The owner decided on 2026-12-15 that Architecture owns a dedicated agent and conversation for
// each repository. The conversation is a global chat whose row names the repository in
// architecture_repository_id. It is shown only on the Architecture page: the list of the overall
// chats leaves it out, and a list that names the repository returns only that repository's.
// Reading, renaming and stopping it work as for every chat, through its agent. It cannot become a
// project, because only a repository chat can.
//
// The modes do not differ. In every mode the agent runs on the runner that holds the checkout,
// and the server holds the conversation.

// ArchitectureRuntime is what the dedicated conversation needs of the Agents part. The methods run
// in the caller's transaction and read no web session.
type ArchitectureRuntime interface {
	// StartArchitectureChat starts the dedicated agent for a chat and returns the agent.
	StartArchitectureChat(ctx context.Context, tx *store.Tx, chatID, repositoryID string, req *webv1.CreateChatRequest) (string, error)
	// SendArchitectureMessage adds a message as the person would. It reports false when the agent
	// can no longer take one.
	SendArchitectureMessage(ctx context.Context, tx *store.Tx, agentID, text string) (bool, error)
	// StopArchitectureChat asks the agent to stop. An agent that has ended needs nothing.
	StopArchitectureChat(ctx context.Context, tx *store.Tx, agentID string) error
}

// ArchitectureConversations starts and addresses the dedicated Architecture conversations. It
// implements architecture.Conversations.
type ArchitectureConversations struct {
	runtime ArchitectureRuntime
}

var _ architecture.Conversations = (*ArchitectureConversations)(nil)

// NewArchitectureConversations returns the conversations over the Agents part.
func NewArchitectureConversations(runtime ArchitectureRuntime) *ArchitectureConversations {
	return &ArchitectureConversations{runtime: runtime}
}

const architectureTitle = "Architecture"

// Start creates the conversation of a repository and starts its agent with the opening message,
// in the caller's transaction. It first ends every earlier live conversation of the repository,
// so that a repository has at most one. The earlier conversations stay readable as history.
func (c *ArchitectureConversations) Start(ctx context.Context, tx *store.Tx, repositoryID string, choice architecture.AgentChoice, title, opening string) (architecture.Conversation, error) {
	none := architecture.Conversation{}
	if c == nil || c.runtime == nil {
		return none, errUnavailable
	}
	request := &webv1.CreateChatRequest{
		Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, Text: opening, RunnerId: choice.RunnerID, Harness: choice.Harness,
		SignInId: choice.SignInID, ModelId: choice.ModelID, EffortId: choice.EffortID,
	}
	if !identifier.MatchString(repositoryID) || !validMessage(opening) || !validChoices(request) {
		return none, errInvalid
	}
	title = strings.TrimSpace(title)
	if !validTitle(title) {
		title = architectureTitle
	}
	// The repository is read without a lock. A report of a machine locks the machine before a
	// repository, and this start locks a machine below, so a lock here could wait in a circle.
	// The caller orders the starts for one repository. A start that slips through is ended by
	// the next one, which ends every earlier live conversation.
	var removed bool
	err := tx.QueryRow(ctx, "SELECT removed FROM repositories WHERE id = $1", repositoryID).Scan(&removed)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && removed {
		return none, errMissing
	}
	if err != nil {
		return none, err
	}
	earlier, err := architectureAgents(ctx, tx, `
SELECT c.agent_id FROM chats c JOIN agents a ON a.id = c.agent_id
WHERE c.architecture_repository_id = $1 AND a.state NOT IN ('stopped', 'failed')
ORDER BY c.id`, repositoryID)
	if err != nil {
		return none, err
	}
	for _, agentID := range earlier {
		if err := c.runtime.StopArchitectureChat(ctx, tx, agentID); err != nil {
			return none, err
		}
	}
	id, err := store.NewID()
	if err != nil {
		return none, err
	}
	agentID, err := c.runtime.StartArchitectureChat(ctx, tx, id, repositoryID, request)
	if err != nil {
		return none, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO chats (id, scope, agent_id, title, architecture_repository_id) VALUES ($1, 'global', $2, $3, $4)`,
		id, agentID, title, repositoryID); err != nil {
		return none, err
	}
	return architecture.Conversation{ChatID: id, AgentID: agentID}, nil
}

// Send adds a message to the conversation as the person would, and wakes its agent. It returns
// architecture.ErrNoConversation when the chat is gone, is not an Architecture conversation, or
// its agent can no longer take a message.
func (c *ArchitectureConversations) Send(ctx context.Context, tx *store.Tx, chatID, text string) error {
	if c == nil || c.runtime == nil {
		return errUnavailable
	}
	if !identifier.MatchString(chatID) {
		return architecture.ErrNoConversation
	}
	if !validMessage(text) {
		return errInvalid
	}
	var agentID string
	err := tx.QueryRow(ctx, `
SELECT c.agent_id FROM chats c JOIN repositories r ON r.id = c.architecture_repository_id
WHERE c.id = $1 AND NOT r.removed`, chatID).Scan(&agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return architecture.ErrNoConversation
	}
	if err != nil {
		return err
	}
	delivered, err := c.runtime.SendArchitectureMessage(ctx, tx, agentID, text)
	if err != nil {
		return err
	}
	if !delivered {
		return architecture.ErrNoConversation
	}
	_, err = tx.Exec(ctx, "UPDATE chats SET updated_at = CURRENT_TIMESTAMP WHERE id = $1", chatID)
	return err
}

// Busy checks the live agent before a job or a different graph takes over its tools.
// The caller holds the repository lock shared with question delivery.
func (c *ArchitectureConversations) Busy(ctx context.Context, tx *store.Tx, chatID string) (bool, error) {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM chats c JOIN agents a ON a.id = c.agent_id
 WHERE c.id = $1 AND c.architecture_repository_id IS NOT NULL AND a.state IN ('starting','working')
)`, chatID).Scan(&busy)
	return busy, err
}

// Interrupt asks the agent of a conversation to stop, for a person who cancels an analysis while
// the agent plans. A conversation that is gone needs nothing. The next analysis starts a new
// conversation.
func (c *ArchitectureConversations) Interrupt(ctx context.Context, tx *store.Tx, chatID string) error {
	if c == nil || c.runtime == nil {
		return errUnavailable
	}
	if !identifier.MatchString(chatID) {
		return nil
	}
	var agentID string
	err := tx.QueryRow(ctx, "SELECT agent_id FROM chats WHERE id = $1 AND architecture_repository_id IS NOT NULL", chatID).Scan(&agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.runtime.StopArchitectureChat(ctx, tx, agentID)
}

// Ended reports whether the agent of a conversation failed or stopped. A runner that cannot run
// the Architecture tools, such as an older one, refuses the start, and its agent fails without a
// turn. The job then stops waiting for the agent's plan.
func (c *ArchitectureConversations) Ended(ctx context.Context, tx *store.ReadTx, chatID string) (bool, error) {
	if !identifier.MatchString(chatID) {
		return true, nil
	}
	var state string
	err := tx.QueryRow(ctx, `
SELECT a.state FROM chats c JOIN agents a ON a.id = c.agent_id
WHERE c.id = $1 AND c.architecture_repository_id IS NOT NULL`, chatID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return state == "failed" || state == "stopped", nil
}

type agentQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func architectureAgents(ctx context.Context, q agentQuerier, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// sweepArchitecture stops the dedicated agents that no Architecture page can reach any more: the
// agent of a repository that was removed, and the agent whose chat left with its repository. Each
// stop has its own transaction, so one machine that is away cannot hold the others.
func (s *Service) sweepArchitecture(ctx context.Context) error {
	runtime, ok := s.runtime.(ArchitectureRuntime)
	if !ok {
		return nil
	}
	var agentIDs []string
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		agentIDs, err = architectureAgents(ctx, tx, `
SELECT a.id FROM agents a
WHERE a.architecture_chat AND a.state NOT IN ('stopped', 'failed') AND NOT EXISTS (
    SELECT FROM chats c JOIN repositories r ON r.id = c.architecture_repository_id
    WHERE c.agent_id = a.id AND NOT r.removed)
  AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id = a.id AND i.start_id = a.start_id)
ORDER BY a.id`)
		return err
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, agentID := range agentIDs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return runtime.StopArchitectureChat(ctx, tx, agentID)
		}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
