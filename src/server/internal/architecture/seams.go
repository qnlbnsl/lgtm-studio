// Package architecture is the server's part for the Architecture page.
//
// The owner decided on 2026-12-15 that Architecture is built into Studio, that it owns a dedicated
// agent and conversation, and that nothing analyses a repository until a person asks for it on the
// Architecture page. The server owns the job and the history of graphs. The runner that holds the
// checkout scans it. The dedicated agent chooses the boundaries from the scan.
//
// The modes differ only in where the runner runs. In the personal mode the local runner scans and
// the local server saves. In the connected modes the remote runner that the person chose scans its
// own checkout, and the server keeps the job and the graphs across reloads and disconnects.
package architecture

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentChoice is what the person chose for the dedicated agent.
type AgentChoice struct {
	// RunnerID is the client that runs the agent. It is the client that holds the checkout.
	RunnerID string
	// Harness is the harness, such as claude or codex. SignInID is the account.
	Harness, SignInID string
	// ModelID and EffortID are empty for the defaults.
	ModelID, EffortID string
}

// Conversation names the dedicated conversation of one repository and its agent.
type Conversation struct {
	ChatID, AgentID string
}

// The sentences of Conversations.Ended after which no other agent of the same choice can go on.
const (
	HarnessSignedOut = "The harness is signed out."
	MachineRemoved   = "The machine was removed."
)

// Conversations starts and addresses the dedicated Architecture conversation of a repository.
// The chats part implements it. A nil Conversations means that the server has no agents, and the
// Architecture part then draws every graph from the scan alone.
//
// The dedicated agent is read-only and has no folder of the checkout. It has the tool set
// AGENT_TOOL_SET_ARCHITECTURE and nothing else. Its chat carries the repository in
// architecture_repository_id and is listed only on the Architecture page.
type Conversations interface {
	// Start creates the conversation of a repository and starts its agent with an opening message.
	// It must work in a context that carries no web session, because a job starts the agent after
	// its scan arrives. A repository has at most one live conversation: Start ends an earlier one.
	Start(ctx context.Context, tx *store.Tx, repositoryID string, choice AgentChoice, title, opening string) (Conversation, error)
	// StartDescriber starts an agent that describes a share of the map beside that conversation,
	// with the same choice, tools and rules. It ends no other agent, and no list shows its chat. It
	// returns machines.ErrAgentLimitReached while the runner runs its most agents,
	// machines.ErrNotReady while the runner checks its agents after it connected, and
	// machines.ErrAccountRefused when the account cannot answer. Send, Interrupt and Ended take its
	// chat like the one of Start.
	StartDescriber(ctx context.Context, tx *store.Tx, repositoryID string, choice AgentChoice, title, opening string) (Conversation, error)
	// Send adds a message to the conversation and wakes its agent. It returns ErrNoConversation
	// when the chat is gone or its agent can no longer take a message.
	Send(ctx context.Context, tx *store.Tx, chatID, text string) error
	// Busy reports whether the current agent is still starting or answering.
	Busy(ctx context.Context, q machines.Querier, chatID string) (bool, error)
	// Interrupt stops the agent of a conversation, so that a cancelled analysis spends no more
	// tokens. The conversation ends with it, and the next question starts a new one. A
	// conversation that is already gone needs nothing and gives no error.
	Interrupt(ctx context.Context, tx *store.Tx, chatID string) error
	// Ended reports whether the agent of a conversation failed or stopped, for example because an
	// older runner refused to start it, and the sentence that names the cause when one is known. A
	// conversation that is gone has ended.
	Ended(ctx context.Context, tx *store.ReadTx, chatID string) (ended bool, cause string, err error)
	// Machines returns the machines that Start, Send and Interrupt can need for the conversations that a
	// repository has: the one of chatID, and those of every earlier agent that still lives.
	Machines(ctx context.Context, q machines.Querier, repositoryID, chatID string) ([]string, error)
}

// ErrNoConversation says that a dedicated conversation is gone or cannot take a message.
var ErrNoConversation = store.NewDomainError("The Architecture conversation is no longer available.")
