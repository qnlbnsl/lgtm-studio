package agents

import (
	"cmp"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	roleRepositoryChat = "repository_chat"
	roleProjectChat    = "project_chat"
	roleGlobalChat     = "global_chat"
)

var (
	errChatPromoting    = chats.ErrPromotionReserved
	errChatParent       = store.NewDomainError("The chat needs an active repository agent or project on this machine.")
	errChatMachine      = store.NewDomainError("The machine is not configured to run agents.")
	errChatCapacity     = machines.ErrAgentLimitReached
	errChatIsolation    = store.NewDomainError("This machine has not verified isolation for the chat.")
	errGlobalChatAction = store.NewDomainError("Overall chats require a managed Codex or Claude sign-in and support read-only text conversations.")
	errChatOpening      = store.NewDomainError("The message and the chat introduction must fit in 32,768 bytes.")
)

// The caller holds the machine lock. The standalone Agents service can
// run without the Chats schema, in which case no staging records exist.
func checkChatChange(ctx context.Context, tx *store.Tx, agentID, role string) error {
	if role != roleRepositoryChat {
		return nil
	}
	var installed bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('chat_promotion_stages') IS NOT NULL").Scan(&installed); err != nil || !installed {
		return err
	}
	return chats.CheckPromotionReservation(ctx, tx, agentID)
}

// StartChat records the chat's first turn, start and reservation in the same
// transaction as the caller's chat record. Only the wire prompt includes the
// introduction. A normal resume continues the session without repeating it.
func (s *Service) StartChat(ctx context.Context, tx *store.Tx, chatID string, req *webv1.CreateChatRequest, opening string) (string, error) {
	return ownSentence(s.startChat(ctx, tx, chatID, req, opening, ""))
}

// ownSentence keeps the sentence of a refusal of the workflow for the website. The caller's write would
// remove it otherwise.
func ownSentence(id string, err error) (string, error) {
	if refusal := publicRefusal(err); refusal != nil {
		return "", refusal
	}
	return id, err
}

// startChat starts a chat. architectureOf names the repository of the dedicated Architecture agent,
// which is a global chat with the Architecture tool set (architecture_chat.go). It is empty for
// every other chat.
func (s *Service) startChat(ctx context.Context, tx *store.Tx, chatID string, req *webv1.CreateChatRequest, opening, architectureOf string) (string, error) {
	architecture := architectureOf != ""
	if req.StudioWorkspace && (architecture || req.Scope != webv1.ChatScope_CHAT_SCOPE_REPOSITORY || req.SkillsLevel != "" || req.PullReview != "" || !validSignInID(req.SignInId) || (req.Harness != "claude" && req.Harness != "codex")) {
		return "", errChatParent
	}
	if !leadReportID.MatchString(chatID) || !validMessageText(req.GetText()) {
		return "", errMessageInvalid
	}
	goal := req.Text
	if opening != "" {
		goal = opening + "\n\n" + goal
	}
	if !validMessageText(goal) {
		return "", errChatOpening
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	agent := &webv1.Agent{Id: id, Name: "Chat " + id, RunMode: modeACP}
	if architecture {
		if req.Scope != webv1.ChatScope_CHAT_SCOPE_GLOBAL {
			return "", errGlobalChatAction
		}
		// The names of the agents without a project are unique, so the name carries the identifier.
		agent.Name = architectureAgentName + " " + id
	}
	c := conversation{chatID: &chatID, opening: &goal}
	switch req.Scope {
	case webv1.ChatScope_CHAT_SCOPE_GLOBAL:
		if req.RepositoryId != "" || req.ProjectId != "" || !leadReportID.MatchString(req.RunnerId) || !validSignInID(req.SignInId) || (req.Harness != "codex" && req.Harness != "claude") {
			return "", errGlobalChatAction
		}
		c.role = roleGlobalChat
		agent.RunnerId, agent.Harness, agent.SignInId = req.RunnerId, req.Harness, &req.SignInId
		agent.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
		agent.ModelId, agent.EffortId = optionalChoice(req.ModelId), optionalChoice(req.EffortId)
		if s.modelPolicy != nil {
			// Only portable sessions carry an account-specific description. A
			// managed token still needs a governed launch for this exact account.
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM sign_ins WHERE id=$1 AND harness=$2 AND sync_session)",
				req.SignInId, req.Harness).Scan(&c.ownerDefault); err != nil {
				return "", err
			}
		}
	case webv1.ChatScope_CHAT_SCOPE_REPOSITORY, webv1.ChatScope_CHAT_SCOPE_PROJECT:
		c.role = roleProjectChat
		if req.Scope == webv1.ChatScope_CHAT_SCOPE_REPOSITORY {
			c.role = roleRepositoryChat
		}
		if (req.ProjectId != "") != (c.role == roleProjectChat) || (req.RepositoryId != "") != (c.role == roleRepositoryChat) {
			return "", errChatParent
		}
		// Discover the machine before locking the parent. A repository chat's
		// internal project is the repository agent's, never an arbitrary project.
		err = tx.QueryRow(ctx, `SELECT id,machine_id FROM projects WHERE NOT archived AND NOT deleted AND
 ((kind='repository' AND repository_id=$1) OR (kind IS DISTINCT FROM 'repository' AND id=$2))`, req.RepositoryId, req.ProjectId).Scan(&agent.ProjectId, &agent.RunnerId)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errChatParent
		}
		if err != nil {
			return "", err
		}
	default:
		return "", errChatParent
	}
	machine, err := s.registry.Lock(ctx, tx, agent.RunnerId)
	if errors.Is(err, machines.ErrNoMachine) {
		return "", errResumeMachineRemoved
	}
	if err != nil {
		return "", err
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil {
		return "", err
	}
	if !held {
		return "", errActionOffline
	}
	if c.role != roleGlobalChat {
		err = tx.QueryRow(ctx, `SELECT a.id,a.harness,a.sign_in_id,
 CASE WHEN a.owner_harness_default THEN a.owner_model_id ELSE a.model_id END,
 CASE WHEN a.owner_harness_default THEN a.owner_effort_id ELSE a.effort_id END,a.run_mode,a.owner_harness_default
 FROM projects p JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id AND a.machine_id=p.machine_id
 JOIN repositories r ON r.id=p.repository_id
 WHERE p.id=$1 AND p.machine_id=$2 AND NOT p.archived AND NOT p.deleted AND NOT r.removed AND a.role='lead'
 FOR SHARE OF p,a,r`, agent.ProjectId, agent.RunnerId).Scan(&c.parent, &agent.Harness, &agent.SignInId, &agent.ModelId, &agent.EffortId, &agent.RunMode, &c.ownerDefault)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errChatParent
		}
		if err != nil {
			return "", err
		}
		if paused, err := startsPaused(ctx, tx, agent.ProjectId, *c.parent, false); err != nil {
			return "", err
		} else if paused {
			return "", projects.ErrPaused
		}
		agent.PermissionLevel, err = passedLevel(ctx, tx, *c.parent)
		if err != nil {
			return "", err
		}
	}
	if s.Workflows != nil {
		profile := workflow.ProfileGlobalChat
		switch {
		case req.Starter && c.role == roleGlobalChat && !architecture:
			profile = workflow.ProfileStarterChat
		case architecture:
			profile = workflow.ProfileArchitecture
		case c.role == roleRepositoryChat:
			profile = workflow.ProfileRepositoryChat
		case c.role == roleProjectChat:
			profile = workflow.ProfileProjectChat
		}
		if _, err = s.Workflows.AssignConversation(ctx, tx, id, req.RepositoryId+architectureOf, profile); err != nil {
			return "", workflowRefusal(err)
		}
		// The chat works at the level of its parent, or below it when its profile permits less.
		if agent.PermissionLevel, err = workflow.FitLevel(ctx, tx, id, agent.PermissionLevel); err != nil {
			return "", workflowRefusal(err)
		}
	}
	if req.StudioWorkspace {
		// The owner picks the account, never a path or a permission override.
		// Bind the checkout to its canonical lead even when it uses a different harness.
		if only, err := workflow.LevelCeiling(ctx, tx, id); err != nil {
			return "", err
		} else if only != "" {
			return "", refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, only)
		}
		if agent.RunnerId != req.RunnerId || agent.PermissionLevel < webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
			return "", errChatParent
		}
		var portable bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM sign_ins WHERE id=$1 AND harness=$2 AND enabled AND sync_session)", req.SignInId, req.Harness).Scan(&portable); err != nil {
			return "", err
		}
		if !portable {
			return "", errChoiceUnavailable
		}
		agent.Harness, agent.SignInId, agent.RunMode = req.Harness, &req.SignInId, modeACP
		agent.ModelId, agent.EffortId = optionalChoice(req.ModelId), optionalChoice(req.EffortId)
		c.ownerDefault = true
	}
	if err = s.checkChatMachine(ctx, tx, machine, agent.Harness, agent.PermissionLevel); err != nil {
		return "", err
	}
	if c.ownerDefault || req.SignInId != "" {
		known, err := s.startStanding(ctx, tx, agent.RunnerId, "", agent.GetSignInId())
		if err != nil {
			return "", err
		}
		// A chat has no queue, so it also names the answer that it would have to wait for.
		if known.Refused = cmp.Or(known.Refused, known.Waits); known.Refused != "" {
			return "", errors.Join(workflowRefusal(refusedSignIn(known)), machines.ErrAccountRefused)
		}
	}
	if c.ownerDefault {
		if err = modelpolicy.CheckOwnerOptions(ctx, tx, agent.RunnerId, agent.ModelId != nil || agent.EffortId != nil); err != nil {
			return "", errChoiceUnavailable
		}
	} else {
		if s.modelPolicy != nil {
			if err = s.chatModel(ctx, tx, agent, c); err != nil {
				return "", err
			}
		}
		offered, err := s.OfferedLevels(ctx, tx, agent.RunnerId, agent.Harness)
		if err != nil {
			return "", err
		}
		if !offered.Offers(agent.PermissionLevel) {
			return "", selection.ErrLevelNotOffered
		}
	}
	if err = s.createConversation(WithSelectedLeadChoice(ctx), tx, agent, req.Text, nil, c); err != nil {
		return "", err
	}
	if architecture {
		// chatFolder reads the mark, here and at every resume.
		if err = markArchitectureChat(ctx, tx, id); err != nil {
			return "", err
		}
	}
	start := &linkv1.StartAgent{
		AgentId: id, ChatId: chatID, GlobalChat: c.role == roleGlobalChat,
		Harness: agent.Harness, ModelId: agent.ModelId, EffortId: agent.EffortId, SignInId: agent.SignInId,
		PermissionLevel: linkv1.PermissionLevel(agent.PermissionLevel), OpeningTurn: 1, Goal: goal,
	}
	if agent.RunMode == modeInteractive {
		modeStart(start, agent.RunMode, 1, &agent.Id)
	}
	if c.ownerDefault {
		err = tx.QueryRow(ctx, "SELECT sign_in_revision FROM agents WHERE id=$1", id).Scan(&start.OwnerAccountRevision)
	} else {
		start.LaunchPolicy, err = s.LeadLaunchPolicy(agent)
	}
	if err != nil {
		return "", err
	}
	folder, err := s.chatFolder(ctx, tx, agent.RunnerId, agent.ProjectId, c.role, start)
	if err != nil {
		return "", err
	}
	instructions, plan, err := s.chatInstructions(ctx, tx, agent.ProjectId, agent.Name, start)
	if err != nil {
		return "", err
	}
	binding, binds := s.commands.(accountStartBinding)
	if binds {
		if err = binding.PrepareAgentStart(ctx, tx, agent.RunnerId, start); err != nil {
			return "", err
		}
	}
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	startID, err := s.commands.EnqueueCommand(ctx, tx, agent.RunnerId, command, resumeStartTTL)
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		return "", errResumeNotReady
	}
	if err != nil {
		return "", err
	}
	if err = s.BindLeadStart(ctx, tx, id, startID); err != nil {
		return "", err
	}
	if binds {
		if err = binding.AgentStartEnqueued(ctx, tx, agent.RunnerId, startID, start); err != nil {
			return "", err
		}
	}
	if !start.GlobalChat || len(start.InstructionsSha256) != 0 {
		if err = s.saveStartSetup(ctx, tx, instructions, plan, agent.RunnerId, id, startID); err != nil {
			return "", err
		}
	}
	if !start.GlobalChat {
		if err = folder.reserve(ctx, tx, id, startID); err != nil {
			return "", err
		}
		if err = recordFolderNeighbours(ctx, tx, folder.id, id); err != nil {
			return "", err
		}
	}
	return id, nil
}

// The machine lock serializes the capacity check with launches and cleanup.
// A stopped session occupies no slot once its exact start has released.
func (s *Service) checkChatMachine(ctx context.Context, tx *store.Tx, m machines.Machine, harness string, level webv1.PermissionLevel) error {
	if !m.RunsAgents {
		return errChatMachine
	}
	if !m.IsolationWorks() || !selection.IsolationAllows(harness, level == webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, m.LastIsolation()) {
		return errChatIsolation
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(m.Facts, &facts); err != nil {
		return err
	}
	return s.checkCapacity(ctx, tx, m.ID, facts.AgentLimit)
}

// checkMachineCapacity refuses another agent on a full machine. The caller holds the machine lock.
func (s *Service) checkMachineCapacity(ctx context.Context, tx *store.Tx, machineID string) error {
	m, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(m.Facts, &facts); err != nil {
		return err
	}
	return s.checkCapacity(ctx, tx, machineID, facts.AgentLimit)
}

func (s *Service) checkCapacity(ctx context.Context, tx *store.Tx, machineID string, limit uint32) error {
	held, err := s.CountHeldLeads(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if held >= limit {
		return errChatCapacity
	}
	return nil
}

// A side conversation needs fresh launch authority. Re-resolve the parent's
// selection with the same account and refuse a fallback to a different model.
func (s *Service) chatModel(ctx context.Context, tx *store.Tx, a *webv1.Agent, c conversation) error {
	var r *webv1.ModelResolution
	var err error
	if c.parent != nil {
		// A legacy parent can predate model policy. Its new chat still needs
		// a fresh resolution and its own assignment before the first start.
		parent, e := s.modelPolicy.Selection(ctx, tx, *c.parent, "")
		if e != nil {
			return e
		}
		r, err = s.resolveResumeModels(ctx, tx, a.RunnerId, *c.parent, a.ProjectId, a.RunMode, a.GetSignInId(), parent, false)
	} else {
		if err = modelpolicy.CheckRunner(ctx, tx, a.RunnerId, false); err != nil {
			return errChoiceUnavailable
		}
		request, e := modelpolicy.WorkRequest(webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, 0, 0, nil)
		if e != nil {
			return e
		}
		request.TargetMachine, request.TargetSignIn = a.RunnerId, a.GetSignInId()
		r, err = s.modelPolicy.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{Request: request, LaunchID: a.Id, AssignmentID: a.Id})
	}
	if err != nil {
		return err
	}
	selected := r.GetSelection()
	if selected == nil || selected.Harness != a.Harness ||
		a.ModelId != nil && a.GetModelId() != selected.ModelId ||
		a.EffortId != nil && a.GetEffortId() != selected.EffortId ||
		valueOrBlank(startSignInID(resolvedSignIn(r))) != a.GetSignInId() {
		return errChoiceUnavailable
	}
	a.ModelId, a.EffortId = &selected.ModelId, &selected.EffortId
	a.ModelSelection = &webv1.AgentModelSelection{Requested: r}
	return nil
}

func (s *Service) chatFolder(ctx context.Context, tx *store.Tx, machine, project, role string, start *linkv1.StartAgent) (resumedFolder, error) {
	if role == roleGlobalChat {
		// A global chat has no folder. Equip assigns the starter profile's
		// proposal tool separately from the dedicated Architecture tools.
		architecture, err := architectureChat(ctx, tx, start.AgentId)
		if err != nil {
			return resumedFolder{}, err
		}
		if architecture {
			start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
		}
		return resumedFolder{}, nil
	}
	folder, err := s.resumeFolder(ctx, tx, start.AgentId, machine, start)
	if errors.Is(err, pgx.ErrNoRows) {
		return resumedFolder{}, errChatParent
	}
	if err != nil {
		return resumedFolder{}, err
	}
	if role == roleRepositoryChat {
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY
	} else {
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT
	}
	if start.ReadOnlyFolders, err = projects.ReadOnlyFolders(ctx, tx, project); err != nil {
		return resumedFolder{}, err
	}
	start.GitIdentity, start.RemoveCredits, err = s.startGit(ctx, tx, project)
	return folder, err
}

func (s *Service) chatInstructions(ctx context.Context, tx *store.Tx, project, name string, start *linkv1.StartAgent) (roles.Instructions, roles.StartPlan, error) {
	if start.GlobalChat || s.roles == nil {
		prompt, err := s.equip(ctx, tx, start, "")
		if err != nil || s.roles == nil || prompt == "" {
			return roles.Instructions{}, nil, err
		}
		// A chat without a folder gets the prompt of its profile, and no agent files.
		instructions := roles.PromptOnly(webv1.AgentRole_AGENT_ROLE_BUILDER, prompt)
		start.InstructionsSha256 = instructions.Hash()
		return instructions, nil, nil
	}
	if start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
		return s.composeStart(ctx, tx, webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT, name, project, start.Harness, start, "")
	}
	prompt, err := s.equip(ctx, tx, start, "")
	if err != nil {
		return roles.Instructions{}, nil, err
	}
	return s.roles.ComposeProjectChat(ctx, tx, project, start, prompt)
}
