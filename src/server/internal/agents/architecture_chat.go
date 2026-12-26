package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The owner decided on 2026-12-15 that Architecture owns a dedicated agent for each repository.
// The agent is a global chat: read-only, without a folder of the checkout, on the runner, the
// harness, the account and the model that the person chose. It differs from every other global
// chat in one thing: its start carries the tool set AGENT_TOOL_SET_ARCHITECTURE.
//
// The agent keeps the role global_chat, and the column agents.architecture_chat marks it. A role
// of its own would have to be added to every rule that names the global chat: the read-only level,
// the refusal of a mode change, of attachments and of a level change, the idle rule, the model
// dispatch and the lists of the website. With the mark, all of those rules keep applying, and only
// two places read it: the start, which sends the tool set, and the tool route, which admits the
// agent to the Architecture tools and to no other tool.
//
// The modes do not differ. In every mode the agent runs on the runner that holds the checkout.

// architectureAgentName begins the name of every dedicated Architecture agent.
const architectureAgentName = "Architecture"

var (
	errArchitectureAgent = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"Only the Architecture agent of a repository has the Architecture tools.")
	errArchitectureOnly = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"The Architecture agent has only the Architecture tools.")
)

// markArchitectureChat marks a global chat that was just created as the dedicated Architecture
// agent's.
func markArchitectureChat(ctx context.Context, tx *store.Tx, agentID string) error {
	tag, err := tx.Exec(ctx, "UPDATE agents SET architecture_chat = true WHERE id = $1 AND role = $2", agentID, roleGlobalChat)
	if err == nil && tag.RowsAffected() != 1 {
		return errActionInternal
	}
	return err
}

// architectureChat says whether an agent is a dedicated Architecture agent.
func architectureChat(ctx context.Context, q machines.Querier, agentID string) (bool, error) {
	var marked bool
	err := q.QueryRow(ctx, "SELECT architecture_chat FROM agents WHERE id = $1 AND role = $2", agentID, roleGlobalChat).Scan(&marked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return marked, err
}

// StartArchitectureChat starts the dedicated Architecture agent of a repository for the chat
// chatID, in the caller's transaction. It gets the repository's version of its profile. The request names the runner, the harness, the account,
// and optionally the model and the effort. Its text is the opening message. The start carries the
// tool set AGENT_TOOL_SET_ARCHITECTURE, and every rule of a global chat applies to it.
//
// It reads no web session, so a job can call it after its scan arrives.
func (s *Service) StartArchitectureChat(ctx context.Context, tx *store.Tx, chatID, repositoryID string, req *webv1.CreateChatRequest) (string, error) {
	if repositoryID == "" {
		return "", errChatParent
	}
	start := &webv1.CreateChatRequest{
		Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, Text: req.GetText(), RunnerId: req.GetRunnerId(), Harness: req.GetHarness(),
		SignInId: req.GetSignInId(), ModelId: req.GetModelId(), EffortId: req.GetEffortId(),
	}
	id, err := s.startChat(ctx, tx, chatID, start, "", repositoryID)
	refused := errors.Is(err, machines.ErrAccountRefused)
	if id, err = ownSentence(id, err); refused {
		err = errors.Join(err, machines.ErrAccountRefused)
	}
	return id, err
}

// SendArchitectureMessage adds a message to the dedicated Architecture agent as the person would
// in a chat: it begins a turn of an idle agent and waits in the queue of a working one. It
// reports false when the agent can no longer take a message, because it is gone, it has ended or
// it is stopping. An agent that is still starting, and a machine that is not connected, are
// errors that pass.
func (s *Service) SendArchitectureMessage(ctx context.Context, tx *store.Tx, agentID, text string) (bool, error) {
	if !leadReportID.MatchString(agentID) || !validMessageText(text) {
		return false, errMessageInvalid
	}
	machine, lead, found, err := s.architectureLead(ctx, tx, agentID)
	if err != nil || !found || lead.final() {
		return false, err
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil {
		return false, err
	}
	if !held {
		return false, errActionOffline
	}
	_, err = s.deliverMessageWith(ctx, tx, machine.ID, lead, ownerMessage, text, nil, false, true)
	if errors.Is(err, errActionEnded) || errors.Is(err, errActionStopping) {
		return false, nil
	}
	return err == nil, err
}

// StopArchitectureChat asks the dedicated Architecture agent to stop, as the person's Stop does.
// An agent that is gone or has ended needs nothing. The stop is recorded when the machine is not
// connected, and it reaches the machine later.
func (s *Service) StopArchitectureChat(ctx context.Context, tx *store.Tx, agentID string) error {
	machine, lead, found, err := s.architectureLead(ctx, tx, agentID)
	if err != nil || !found || lead.final() {
		return err
	}
	if lead.startID == nil {
		// The agent was never bound to a start, so no process can run for it.
		return nil
	}
	return s.stopAgent(ctx, tx, machine, lead)
}

// architectureLead locks the machine of a dedicated Architecture agent and reads the agent for an
// action. It reports false for an agent that is unknown, retired, not marked, or whose machine
// was removed.
func (s *Service) architectureLead(ctx context.Context, tx *store.Tx, agentID string) (machines.Machine, actionLead, bool, error) {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1 AND architecture_chat", agentID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return machines.Machine{}, actionLead{}, false, nil
	}
	if err != nil {
		return machines.Machine{}, actionLead{}, false, err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return machines.Machine{}, actionLead{}, false, nil
	}
	if err != nil {
		return machines.Machine{}, actionLead{}, false, err
	}
	lead := actionLead{agentID: agentID, globalChat: true}
	err = tx.QueryRow(ctx, `
SELECT start_id, state, active_turn FROM agents
WHERE id = $1 AND machine_id = $2 AND architecture_chat AND role = $3 AND NOT chat_retired`,
		agentID, machineID, roleGlobalChat).Scan(&lead.startID, &lead.state, &lead.activeTurn)
	if errors.Is(err, pgx.ErrNoRows) {
		return machines.Machine{}, actionLead{}, false, nil
	}
	return machine, lead, err == nil, err
}

// CheckArchitectureTool is the rule of the tool route for the dedicated Architecture agent. A
// call of an Architecture tool is admitted only from a dedicated Architecture agent of this
// machine, during its turn. Such an agent is admitted to no other tool. It returns whether the
// caller is a dedicated Architecture agent, and a refusal that the agent reads.
func CheckArchitectureTool(ctx context.Context, q machines.Querier, machineID, agentID string, architectureTool bool) (bool, error) {
	var marked bool
	var state string
	err := q.QueryRow(ctx, `
SELECT architecture_chat AND role = $3 AND NOT chat_retired, state FROM agents WHERE id = $1 AND machine_id = $2`,
		agentID, machineID, roleGlobalChat).Scan(&marked, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		marked, err = false, nil
	}
	if err != nil {
		return false, err
	}
	switch {
	case architectureTool && !marked:
		return false, errArchitectureAgent
	case !architectureTool && marked:
		return true, errArchitectureOnly
	case architectureTool && state != "working":
		return true, errToolAgentNotWorking
	}
	return marked, nil
}

// MapToolRepository returns the repository of an agent that may call the
// map tools, which read the saved Architecture map of the repository of the agent's own project
// (2026-12-18). The agent must be live on this machine, outside a chat, in a work project that is
// neither archived nor deleted. Chats, the repository agent and the dedicated Architecture agent get
// false. The Workflow part checked before that the agent's profile has the tool.
func MapToolRepository(ctx context.Context, q machines.Querier, machineID, agentID string) (string, bool, error) {
	if machineID == "" || agentID == "" {
		return "", false, nil
	}
	var repositoryID string
	err := q.QueryRow(ctx, `
SELECT p.repository_id FROM agents AS a JOIN projects AS p ON p.id = a.project_id
WHERE a.id = $1 AND a.machine_id = $2 AND a.chat_id IS NULL AND NOT a.architecture_chat
    AND a.state IN ('idle', 'working') AND NOT p.archived AND NOT p.deleted
    AND coalesce(p.kind, '') <> 'repository'
    AND EXISTS (SELECT FROM repositories AS r WHERE r.id = p.repository_id AND NOT r.scratch)`,
		agentID, machineID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return repositoryID, true, nil
}
