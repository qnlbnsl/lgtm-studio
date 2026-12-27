package projects

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type promotionClient interface {
	Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
}

type promotionLifecycle interface {
	StopIdleChat(context.Context, *store.Tx, string, time.Time) error
	CopyChatHistory(context.Context, *store.Tx, string, string) (uint64, string, error)
}

func (s *Service) SetPromotionClient(client promotionClient) { s.promotionClient = client }

var (
	errChatUnavailable = store.NewDomainError("This repository chat is no longer available for promotion.")
	errChatBusy        = store.NewDomainError("Finish the current turn and answer pending requests before promoting this chat.")
	errChatConflict    = store.NewDomainError("Studio could not separate the chat’s edits from other changes. Check the repository for overlapping or staged edits, resolve them, and try again.")
	errChatStage       = store.NewDomainError("The machine could not prepare the project worktree. Check the main branch and reconnect the runner before retrying.")
)

// PromotionStage reserves one worktree and one changing call. Only its
// identifiers, fingerprint and result need to survive a server restart.
type PromotionStage struct {
	ProjectID, LeadID, CallID, Fingerprint string
	SessionReady                           *bool
	Refused                                bool
	call                                   *linkv1.MachineCall
}

type chatPromotion struct {
	stage                                    *PromotionStage
	startID                                  string
	revision                                 int64
	lifecycle                                promotionLifecycle
	source, folder, session, title, proposal string
	replaceLive                              bool
}

var errPrepared = errors.New("promotion stage prepared")

// PrepareChatPromotion runs normal launch checks in a savepoint. Discard the
// provisional stop, lead, project and feed entries before reserving the copy.
// No start command is queued until PromoteChat rechecks the launch.
func (s *Service) PrepareChatPromotion(ctx context.Context, tx *store.Tx, chat *webv1.Chat, goal string, stage *PromotionStage) error {
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		_, _, err := s.PromoteChat(ctx, child, chat, goal, stage)
		if err == nil {
			return errChatUnavailable
		}
		return err
	})
	if err == errPrepared {
		return nil
	}
	return err
}

// PromoteChat runs the same checks on both sides of staging. Only the durable
// start can release originals, after checking both copies again.
func (s *Service) PromoteChat(ctx context.Context, tx *store.Tx, chat *webv1.Chat, goal string, stage *PromotionStage) (string, string, error) {
	if chat.GetScope() != webv1.ChatScope_CHAT_SCOPE_REPOSITORY || chat.ProjectId != "" ||
		chat.Id == "" || chat.AgentId == "" || chat.RepositoryId == "" || chat.RunnerId == "" {
		return "", "", errChatUnavailable
	}
	if len(goal) > maxProjectGoalBytes || !validFolderFactText(goal) || strings.TrimSpace(goal) == "" {
		return "", "", ErrProjectPromptTooLong
	}
	lifecycle, ok := s.agents.(promotionLifecycle)
	if !ok || s.promotionClient == nil {
		return "", "", errProjectStartNotReady
	}
	if _, err := s.registry.Lock(ctx, tx, chat.RunnerId); err != nil {
		return "", "", err
	}
	p := &chatPromotion{stage: stage, lifecycle: lifecycle, source: chat.AgentId, title: chat.Title, proposal: chat.GetPromotion().GetGoal()}
	msg := &webv1.CreateProjectRequest{RunnerId: chat.RunnerId, RepositoryId: chat.RepositoryId,
		Goal: goal, Kind: webv1.ProjectKind_PROJECT_KIND_WORK}
	var state string
	var held bool
	var cutoff time.Time
	var permission webv1.PermissionLevel
	var mode webv1.RunMode
	err := tx.QueryRow(ctx, `
SELECT a.state, a.holds_folder, a.harness,
       CASE WHEN a.owner_harness_default THEN a.owner_model_id ELSE a.model_id END,
       CASE WHEN a.owner_harness_default THEN a.owner_effort_id ELSE a.effort_id END, a.sign_in_id,
       least(`+workflow.PassedLevel("a")+`, `+workflow.PassedLevel("parent")+`),
       a.run_mode, a.owner_harness_default, coalesce(a.session_id, ''),
       p.folder_id, transaction_timestamp(), coalesce(a.start_id,''), a.thread_revision
FROM agents a JOIN projects p ON p.id=a.project_id
JOIN agents parent ON parent.id=p.lead_agent_id AND parent.project_id=p.id AND parent.role='lead'
WHERE a.id=$1 AND a.chat_id=$2 AND a.role='repository_chat' AND NOT a.chat_retired
  AND a.machine_id=$3 AND p.machine_id=a.machine_id AND p.repository_id=$4
  AND p.kind='repository' AND NOT p.archived AND NOT p.deleted AND p.lead_agent_id=a.started_by_agent_id
  AND NOT EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id=a.id)
  AND NOT EXISTS (SELECT FROM agent_waiting_notices n WHERE n.lead_id=a.id)
  AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id=a.id AND i.start_id=a.start_id)
FOR UPDATE OF a`, chat.AgentId, chat.Id, chat.RunnerId, chat.RepositoryId).Scan(
		&state, &held, &msg.Harness, &msg.ModelId, &msg.EffortId, &msg.SignInId, &permission, &mode,
		&msg.OwnerHarnessDefault, &p.session, &p.folder, &cutoff, &p.startID, &p.revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errChatUnavailable
	}
	if err != nil {
		return "", "", err
	}
	// A destination may have reserved the session while promotion waited for the source row.
	// Read the claim in a separate statement under the lock to see that transaction's commit.
	if p.session != "" {
		var claimed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
SELECT FROM native_session_heads h JOIN native_session_backups b ON b.id=h.backup_id
WHERE h.agent_id=$1 AND b.session_id=$2 AND `+sessionrecovery.Claimed+`)`, p.source, p.session).Scan(&claimed); err != nil {
			return "", "", err
		}
		if claimed {
			return "", "", errChatUnavailable
		}
	}
	if !validProjectPermission(permission) || !projectHarness(msg.Harness) || msg.GetSignInId() != chat.SignInId {
		return "", "", errChatUnavailable
	}
	msg.RunMode = &mode
	switch state {
	case "idle":
		if err := lifecycle.StopIdleChat(ctx, tx, p.source, cutoff); err != nil {
			return "", "", err
		}
		var stopping bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM agent_stop_intents i
JOIN agents a ON a.id=i.agent_id AND a.start_id=i.start_id WHERE a.id=$1 AND i.command_id IS NOT NULL)`, p.source).Scan(&stopping); err != nil {
			return "", "", err
		}
		if !stopping || !held {
			return "", "", errChatBusy
		}
		p.replaceLive = true
	case "failed", "stopped":
		if held {
			return "", "", errChatBusy
		}
	default:
		return "", "", errChatBusy
	}
	if _, err = tx.Exec(ctx, "UPDATE agents SET chat_retired=true WHERE id=$1", p.source); err != nil {
		return "", "", err
	}
	reply, err := s.startProjectFrom(ctx, tx, msg, permission, p, nil)
	if err != nil {
		return "", "", err
	}
	var result webv1.CreateProjectResponse
	if err := proto.Unmarshal(reply, &result); err != nil {
		return "", "", err
	}
	return result.ProjectId, result.LeadAgentId, nil
}

func bindChatPromotion(ctx context.Context, tx *store.Tx, msg *webv1.CreateProjectRequest, p *chatPromotion, start *linkv1.StartAgent) error {
	if start.Harness != msg.Harness || start.GetSignInId() != msg.GetSignInId() {
		return ErrLeadChoiceUnavailable
	}
	stage := &linkv1.StageChatPromotion{SourceAgentId: p.source, LeadAgentId: start.AgentId,
		FolderTarget: start.FolderTarget, Branch: start.GetWorktreeBranch(), StartPoint: start.GetWorktreeStartPoint(),
		Harness: start.Harness}
	if (start.Harness == "codex" || start.Harness == "claude") && sessionbackup.ValidID(p.session) &&
		start.RunMode != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		stage.SessionId = p.session
	}
	plan := p.stage
	plan.call = &linkv1.MachineCall{CallId: plan.CallID, CheckoutPath: start.ResolvedPath, Changes: true,
		Kind: &linkv1.MachineCall_StageChatPromotion{StageChatPromotion: stage}}
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(plan.call)
	if err != nil {
		return err
	}
	// A receipt belongs to one source start and thread revision. Even if a
	// new turn has already returned to idle, it cannot use an older copy.
	hash := sha256.New()
	fmt.Fprintf(hash, "%q %q %q %d ", msg.RunnerId, msg.GetSignInId(), p.startID, p.revision)
	hash.Write(encoded)
	fingerprint := fmt.Sprintf("%x", hash.Sum(nil))
	if plan.Fingerprint != "" && plan.Fingerprint != fingerprint {
		return store.NewDomainError("The chat or its checkout changed. Decline the pending promotion and propose it again.")
	}
	if plan.SessionReady == nil {
		plan.Fingerprint = fingerprint
		return errPrepared
	}
	turn, handover, err := p.lifecycle.CopyChatHistory(ctx, tx, p.source, start.AgentId)
	if err != nil {
		return err
	}
	if stage.SessionId != "" && *plan.SessionReady {
		start.ResumeSessionId = &stage.SessionId
	}
	start.PromotionSourceAgentId, start.OpeningTurn, start.KeepCheckout = p.source, turn, true
	start.Goal = PromotionPrompt(start.Goal, handover, p.proposal)
	return nil
}

// StageChatPromotion runs without a database transaction. The runner caches
// both success and refusal by call ID. A transport failure is ambiguous, so
// only an explicit refusal allows the next attempt to use a fresh call ID.
func (s *Service) StageChatPromotion(ctx context.Context, machine string, plan *PromotionStage) error {
	answer, err := s.promotionClient.Call(ctx, machine, machinecalls.Request{Call: plan.call})
	if err != nil {
		return errChatStage
	}
	if refusal := answer.Reply.GetError(); refusal != nil {
		plan.Refused = true
		if refusal.Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY {
			if refusal.Detail == uncommittedBaseMessage {
				return store.NewDomainError(uncommittedBaseMessage)
			}
			return errChatConflict
		}
		return errChatStage
	}
	reply := answer.Reply.GetStageChatPromotion()
	if reply == nil {
		return errChatStage
	}
	plan.SessionReady = &reply.SessionReady
	return nil
}

// PromotionPrompt keeps the complete owner goal and phase steps. Only the contextual excerpt may
// be shortened. A copied session can also fall back to this input if missing.
func PromotionPrompt(prompt, handover, proposal string) string {
	const prefix = "The repository chat became this project. Work in the new project worktree. Use read_promoted_chat to consult the original conversation. The following handover is historical context.\n\n"
	const suffix = "\n\nThe owner approved this project goal and its instructions.\n\n"
	if proposal != "" && proposal != prompt {
		handover += "\n\nOriginal proposal\n" + proposal
	}
	room := maxProjectGoalBytes - len(prefix) - len(suffix) - len(prompt)
	if room <= 0 {
		return prompt
	}
	if len(handover) > room {
		for room > 0 && !utf8.RuneStart(handover[room]) {
			room--
		}
		handover = handover[:room]
	}
	return prefix + handover + suffix + prompt
}
