package agents

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// choicesCommandTTL is the lifetime of the command SetChoices.
const choicesCommandTTL = 2 * time.Minute

// choiceLimit is the longest model or effort identifier in bytes, as the link allows.
const choiceLimit = 128

var errChoiceUnavailable = store.NewDomainError("The selected agent choice is not available on this machine.")

// choicesAgent is what a change of model and effort reads of an agent.
type choicesAgent struct {
	id, machineID, harness, state string
	startID                       *string
	modelID, effortID             *string
	requestedModel                *string
	requestedEffort               *string
	// commandID is the SetChoices that carries the requested values. It is nil while the request
	// waits for the end of the agent's turn.
	commandID  *string
	activeTurn *int64
	lastTurn   int64
	// released says that the idle agent gave its process back, or does so now.
	released bool
}

// Retain a successful manual change for resume, separately from the
// effective identifiers reported by a running harness. A change that keeps the model keeps the name
// by which the owner chose it, because the account can offer that model by a short name.
const updateAgentChoice = `UPDATE agents SET model_id = $2, effort_id = $3,
    owner_model_id = CASE WHEN NOT owner_harness_default THEN NULL
        WHEN model_id = $2 THEN coalesce(owner_model_id, $2) ELSE $2 END,
    owner_effort_id = CASE WHEN owner_harness_default THEN $3 END`

const choicesAgentColumns = `id, machine_id, harness, state, start_id, model_id, effort_id, requested_model_id,
    requested_effort_id, choices_command_id, active_turn, last_turn, coalesce(idle_release IN ('releasing', 'released'), false)`

func scanChoicesAgent(row pgx.Row) (choicesAgent, error) {
	var agent choicesAgent
	err := row.Scan(&agent.id, &agent.machineID, &agent.harness, &agent.state, &agent.startID, &agent.modelID, &agent.effortID,
		&agent.requestedModel, &agent.requestedEffort, &agent.commandID, &agent.activeTurn, &agent.lastTurn, &agent.released)
	return agent, err
}

// living reports whether the agent has a start whose session the command SetChoices can reach.
func (a choicesAgent) living() bool {
	return a.startID != nil && !a.released && (a.state == "starting" || a.state == "working" || a.state == "idle")
}

// noteTurn is the turn in which a note of the agent's choices is placed.
func (a choicesAgent) noteTurn() int64 {
	if a.activeTurn != nil {
		return *a.activeTurn
	}
	return a.lastTurn
}

// target returns the model and effort that the agent has once a waiting request is applied.
func (a choicesAgent) target() (*string, *string) {
	if a.requestedModel != nil {
		return a.requestedModel, a.requestedEffort
	}
	return a.modelID, a.effortID
}

// SetAgentChoices changes the model and effort of an agent, as the contract describes. A choice
// that the agent's machine does not offer is refused. A living agent gets the command SetChoices:
// an idle agent at once, a working or starting agent when its turn ends, because a choice applies
// from the next turn. A final agent stores the choice for its next start, without a note.
func (s *Service) SetAgentChoices(ctx context.Context, req *connect.Request[webv1.SetAgentChoicesRequest]) (*connect.Response[webv1.SetAgentChoicesResponse], error) {
	agentID, model, effort := req.Msg.GetAgentId(), req.Msg.GetModelId(), req.Msg.EffortId
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if !validLeadReportText(model, choiceLimit) || !validOptionalLeadReportText(effort, choiceLimit) {
		return nil, invalidActionID()
	}
	signInID := req.Msg.SignInId
	if signInID != nil && !validSignInID(*signInID) {
		return nil, invalidActionID()
	}
	if signInID != nil && !s.signInsHeld() {
		// A server without the Sign-ins part keeps no sign-in of an agent.
		return nil, agentActionError(connect.CodeUnimplemented, "The sign-in of an agent cannot be changed yet.")
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	// An empty key would opt out of Store receipt validation.
	if len(keys) != 1 || keys[0] == "" {
		return nil, agentActionWriteError(store.ErrInvalidRequestKey)
	}
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(agentID)))
	fingerprint = append(fingerprint, agentID...)
	fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(model)))
	fingerprint = append(fingerprint, model...)
	if effort != nil {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(*effort)))
		fingerprint = append(fingerprint, *effort...)
	}
	if signInID != nil {
		// A sign-in follows a marker, so that it never reads as an effort.
		fingerprint = append(fingerprint, 0xff)
		fingerprint = append(fingerprint, *signInID...)
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: actionOwner, Procedure: lgtmv1connect.AgentServiceSetAgentChoicesProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	response := new(webv1.SetAgentChoicesResponse)
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := s.setAgentChoicesAndSignIn(ctx, tx, agentID, model, effort, signInID); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if err != nil {
		return nil, choicesWriteError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, agentActionWriteError(errActionInternal)
	}
	return connect.NewResponse(response), nil
}

// choicesWriteError maps an error of the write of SetAgentChoices to the response's code and sentence.
func choicesWriteError(err error) error {
	if errors.Is(err, errChoiceUnavailable) {
		return connect.NewError(connect.CodeFailedPrecondition, errChoiceUnavailable)
	}
	if errors.Is(err, ErrLeadSignInUnavailable) {
		return connect.NewError(connect.CodeFailedPrecondition, ErrLeadSignInUnavailable)
	}
	return agentActionWriteError(err)
}

// setAgentChoices applies the owner's model and effort in one write under the lock of the agent's
// machine.
func (s *Service) setAgentChoices(ctx context.Context, tx *store.Tx, agentID, model string, effort *string) error {
	return s.setAgentChoicesAndSignIn(ctx, tx, agentID, model, effort, nil)
}

// setAgentChoicesAndSignIn applies the owner's model, effort and sign-in in one write under the
// lock of the agent's machine. A nil sign-in keeps the agent's sign-in.
func (s *Service) setAgentChoicesAndSignIn(ctx context.Context, tx *store.Tx, agentID, model string, effort, signInID *string) error {
	if s.modelPolicy != nil {
		selection, err := s.modelPolicy.Selection(ctx, tx, agentID, "")
		if err != nil {
			return err
		}
		if selection == nil {
			// A lead that never started has the request of its project, which every start resolves again.
			if selection, err = savedLeadRequest(ctx, tx, agentID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if selection != nil {
			return errChoiceUnavailable
		}
	}
	var machineID string
	var chat, owner bool
	err := tx.QueryRow(ctx, "SELECT machine_id,chat_id IS NOT NULL,owner_harness_default FROM agents WHERE id = $1", agentID).Scan(&machineID, &chat, &owner)
	if chat {
		return errChoiceUnavailable
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errActionNoAgent
	}
	if err != nil {
		return err
	}
	machine, lockErr := s.registry.Lock(ctx, tx, machineID)
	if lockErr != nil && !errors.Is(lockErr, machines.ErrNoMachine) {
		return lockErr
	}
	agent, err := scanChoicesAgent(tx.QueryRow(ctx, `SELECT `+choicesAgentColumns+` FROM agents WHERE id = $1 FOR UPDATE`, agentID))
	if err != nil {
		return err
	}
	chosenSignIn := signInID
	if chosenSignIn == nil && (owner || agent.harness == "antigravity" || agent.harness == "claude") {
		if err := tx.QueryRow(ctx, "SELECT sign_in_id FROM agents WHERE id = $1", agentID).Scan(&chosenSignIn); err != nil {
			return err
		}
	}
	var description *webv1.HarnessDescription
	if owner {
		if err := modelpolicy.CheckOwnerOptions(ctx, tx, machineID, true); err != nil {
			return errChoiceUnavailable
		}
		description, err = readOwnerHarnessDescription(ctx, tx, machineID, agent.harness, deref(chosenSignIn))
	} else if agent.harness == "claude" && chosenSignIn == nil {
		// Editing retained legacy choices does not launch a process. CreateLead, worker starts,
		// and Resume independently require a Studio credential before a Claude launch.
		description, err = readLeadHarnessDescription(ctx, tx, machineID, agent.harness)
	} else {
		description, err = readStartHarnessDescription(ctx, tx, machineID, agent.harness, deref(chosenSignIn))
	}
	if err != nil {
		return err
	}
	if !supportsLeadSelection(agent.harness, description, model, deref(effort)) {
		return errChoiceUnavailable
	}
	if signInID != nil {
		if err := s.changeAgentSignIn(ctx, tx, agent, *signInID, lockErr == nil); err != nil {
			return err
		}
	}
	if !agent.living() {
		// A final agent, which may have outlived its machine, stores the choice for its next start.
		if _, err := tx.Exec(ctx, updateAgentChoice+`, requested_model_id = NULL, requested_effort_id = NULL,
    choices_command_id = NULL WHERE id = $1`, agent.id, model, effort); err != nil {
			return err
		}
		return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent.id)
	}
	if lockErr != nil {
		return lockErr
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil {
		return err
	}
	if !held {
		return errActionOffline
	}
	targetModel, targetEffort := agent.target()
	if deref(targetModel) == model && equalOptional(targetEffort, effort) {
		return nil
	}
	// A newer request replaces a waiting one. It waits for the end of a turn unless the agent is idle.
	if _, err := tx.Exec(ctx, `
UPDATE agents SET requested_model_id = $2, requested_effort_id = $3, choices_command_id = NULL WHERE id = $1`,
		agent.id, model, effort); err != nil {
		return err
	}
	agent.requestedModel, agent.requestedEffort, agent.commandID = &model, effort, nil
	if agent.state == "idle" {
		if err := s.sendChoices(ctx, tx, agent); err != nil {
			return err
		}
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agent.id)
}

// sendChoices queues SetChoices with the agent's requested values and pairs it with the request.
func (s *Service) sendChoices(ctx context.Context, tx *store.Tx, agent choicesAgent) error {
	commandID, err := s.commands.EnqueueCommand(ctx, tx, agent.machineID, &linkv1.Command{
		Action: &linkv1.Command_SetChoices{SetChoices: &linkv1.SetChoices{
			AgentId: agent.id, StartId: *agent.startID, ModelId: *agent.requestedModel, EffortId: agent.requestedEffort,
		}},
	}, choicesCommandTTL)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE agents SET choices_command_id = $2 WHERE id = $1", agent.id, commandID)
	return err
}

// SendChoicesAtTurnEnd sends a change of model and effort that waited for the exact active turn of
// the bound producer, before the report of the turn's end begins the next turn. The command goes
// out before any command that the end of the turn queues, so the next turn runs with the new choice.
func (s *Service) SendChoicesAtTurnEnd(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) error {
	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) || report.GetTurn() == 0 ||
		report.GetTurn() > math.MaxInt64 {
		return nil
	}
	agent, err := scanChoicesAgent(tx.QueryRow(ctx, `SELECT `+choicesAgentColumns+` FROM agents
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND run_id = $4 AND active_turn = $5
    AND handoff_mode IS NULL AND requested_model_id IS NOT NULL AND choices_command_id IS NULL FOR UPDATE`,
		report.GetAgentId(), machineID, report.GetStartId(), report.GetRunId(), int64(report.GetTurn())))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.sendChoices(ctx, tx, agent)
}

// SendHeldChoices sends a change of model and effort that waits while its agent is idle. An agent
// becomes idle without the end of a turn when its start opens no turn, or when a command of its
// turn did not reach it.
func (s *Service) SendHeldChoices(ctx context.Context, tx *store.Tx, machineID, agentID string) error {
	agent, err := scanChoicesAgent(tx.QueryRow(ctx, `SELECT `+choicesAgentColumns+` FROM agents
WHERE id = $1 AND machine_id = $2 AND state = 'idle' AND start_id IS NOT NULL
    AND handoff_mode IS NULL AND requested_model_id IS NOT NULL AND choices_command_id IS NULL FOR UPDATE`, agentID, machineID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.sendChoices(ctx, tx, agent)
}

// SettleChoices applies the outcome of the command SetChoices under the lock of the machine. Done
// changes the agent's model and effort with a note that names them. A failed, expired, unsupported
// or timed out command keeps the old choice with a note that it did not change. An interrupted
// command leaves the run-change rules in charge: a living agent gets the request again when it is
// idle, and an agent whose start ended already stored the request. A replaced command that is done
// only applies its values, because the session runs with them, while the newer request still waits.
func (s *Service) SettleChoices(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	command := settlement.Command.GetSetChoices()
	if command == nil || settlement.Outcome == link.OutcomeRemoved {
		return nil
	}
	agent, err := scanChoicesAgent(tx.QueryRow(ctx, `SELECT `+choicesAgentColumns+` FROM agents
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND requested_model_id IS NOT NULL FOR UPDATE`,
		command.GetAgentId(), settlement.MachineID, command.GetStartId()))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	refresh := link.UseFeedRefresh(ctx)
	if agent.commandID == nil || *agent.commandID != settlement.Command.GetId() {
		if settlement.Outcome != link.OutcomeDone {
			return nil
		}
		if _, err := tx.Exec(ctx, updateAgentChoice+" WHERE id = $1",
			agent.id, command.GetModelId(), command.EffortId); err != nil {
			return err
		}
		return recordLeadReference(tx, refresh, "agents", "", agent.id)
	}
	switch settlement.Outcome {
	case link.OutcomeDone:
		if _, err := tx.Exec(ctx, updateAgentChoice+`, requested_model_id = NULL, requested_effort_id = NULL,
    choices_command_id = NULL WHERE id = $1`, agent.id, command.GetModelId(), command.EffortId); err != nil {
			return err
		}
		labels, err := choiceLabels(ctx, tx, agent, command.GetModelId(), command.EffortId)
		if err != nil {
			return err
		}
		if err := appendSubjectNote(ctx, tx, agent.id, agent.noteTurn(), webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, &labels, refresh); err != nil {
			return err
		}
	case link.OutcomeInterrupted, link.OutcomeHistoryRestored:
		// The runner may or may not have applied the command. The request is sent again when the
		// agent can receive it, and the command is idempotent.
		if _, err := tx.Exec(ctx, "UPDATE agents SET choices_command_id = NULL WHERE id = $1", agent.id); err != nil {
			return err
		}
		if agent.state == "idle" && agent.living() {
			agent.commandID = nil
			if err := s.sendChoices(ctx, tx, agent); err != nil {
				return err
			}
		}
	default:
		if _, err := tx.Exec(ctx, `
UPDATE agents SET requested_model_id = NULL, requested_effort_id = NULL, choices_command_id = NULL WHERE id = $1`,
			agent.id); err != nil {
			return err
		}
		if err := appendSubjectNote(ctx, tx, agent.id, agent.noteTurn(), webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_NOT_CHANGED, nil, refresh); err != nil {
			return err
		}
	}
	return recordLeadReference(tx, refresh, "agents", "", agent.id)
}

// choiceLabels returns the display labels of a model and an effort from the latest description of
// the agent's harness on its machine, joined by " · ". An identifier that the description no longer
// lists is shown as it is.
func choiceLabels(ctx context.Context, tx *store.Tx, agent choicesAgent, model string, effort *string) (string, error) {
	description, err := readLeadHarnessDescription(ctx, tx, agent.machineID, agent.harness)
	if err != nil {
		return "", err
	}
	modelLabel, effortLabel := model, deref(effort)
	for _, offered := range description.GetModels() {
		if offered.GetId() != model {
			continue
		}
		modelLabel = cmp.Or(offered.GetLabel(), model)
		for _, option := range offered.GetEfforts() {
			if effort != nil && option.GetId() == *effort {
				effortLabel = cmp.Or(option.GetLabel(), *effort)
			}
		}
	}
	if effort == nil {
		return truncateSubject(modelLabel), nil
	}
	return truncateSubject(modelLabel + " · " + effortLabel), nil
}

// appendSubjectNote adds a note with an optional subject at the end of the agent's thread.
func appendSubjectNote(ctx context.Context, tx *store.Tx, agentID string, turn int64, note webv1.ThreadNoteKind, subject *string, refresh bool) error {
	var number, revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, note_kind, note_subject)
SELECT id, last_item_number, $2, transaction_timestamp(), thread_revision, 'note', $3, $4 FROM next
RETURNING number, revision`, agentID, turn, int32(note), subject).Scan(&number, &revision)
	if err != nil {
		return err
	}
	key := strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10)
	return recordLeadReference(tx, refresh, threadTopic, agentID, key)
}

// truncateSubject keeps a note's subject within its limit, at a whole character.
func truncateSubject(subject string) string {
	if len(subject) <= maxNoteSubject {
		return subject
	}
	end := maxNoteSubject
	for end > 0 && !utf8.RuneStart(subject[end]) {
		end--
	}
	return subject[:end]
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func equalOptional(a, b *string) bool {
	return (a == nil) == (b == nil) && deref(a) == deref(b)
}
