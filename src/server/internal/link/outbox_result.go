package link

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AcceptResult records the first result for a dispatched attempt on the current stream.
func (s *State) AcceptResult(ctx context.Context, machineID, streamID string, result *linkv1.CommandResult) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.lockCommandStream(ctx, tx, machineID, streamID)
		if err != nil {
			return err
		}
		if machine.Approval != machines.ApprovalApproved {
			return nil
		}
		id, attempt, watermark := result.GetCommandId(), result.GetAttempt(), result.GetLastEventNumber()
		if !canonicalUUID.MatchString(id) || attempt == 0 || watermark > math.MaxInt64 {
			return ErrInvalidMessage
		}
		commands, err := readCommandsToSettle(ctx, tx, `
WHERE id = $1
  AND machine_id = $2
  AND sent_stream_id = $3
  AND attempt = $4
  AND dispatched
  AND outcome IS NULL
  AND staged_outcome IS NULL`, id, machineID, streamID, int64(attempt))
		if err != nil || len(commands) == 0 {
			return err
		}
		command := commands[0]
		outcome := commandOutcome(result.GetOutcome())
		if command.kind == "set_state" && outcome == OutcomeExpired {
			outcome = OutcomeFailed
		}
		push := result.GetPushBranch()
		if command.gitRemote && push != nil {
			command.pushResult, err = encodeCheckoutPush(command.payload, push, outcome)
			if err != nil {
				return err
			}
		} else if push != nil {
			reason := push.GetFailureReason()
			unspecified := linkv1.PushFailureReason_PUSH_FAILURE_REASON_UNSPECIFIED
			validSuccess := outcome == OutcomeDone && actionCommit.MatchString(push.GetRemoteCommit()) &&
				(push.GetLocalCommit() == "" || actionCommit.MatchString(push.GetLocalCommit())) &&
				push.GetFailure() == "" && reason == unspecified
			validFailure := outcome == OutcomeFailed && push.GetRemoteCommit() == "" && push.GetPublished() == 0 && push.GetLocalCommit() == "" &&
				validRequiredReportText(push.GetFailure(), 512) &&
				(reason == unspecified || reason == linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED ||
					reason == linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK)
			if command.kind != CommandPushBranch || push.GetGitRemote() != nil || !validSuccess && !validFailure {
				return ErrInvalidMessage
			}
			command.pushResult, err = proto.Marshal(&linkv1.PushBranchResult{
				RemoteCommit: push.GetRemoteCommit(), Published: push.GetPublished(), LocalCommit: push.GetLocalCommit(),
				Failure: push.GetFailure(), FailureReason: reason,
			})
			if err != nil {
				return ErrInvalidMessage
			}
		} else if command.kind == CommandPushBranch && outcome == OutcomeDone {
			return ErrInvalidMessage
		}
		var mark uint64
		if err := tx.QueryRow(ctx, `SELECT event_mark FROM link_machines WHERE machine_id = $1`, machineID).Scan(&mark); err != nil {
			return err
		}
		if watermark <= mark {
			return s.finishCommand(ctx, tx, machineID, command, outcome, &watermark, streamID)
		}
		if _, err := tx.Exec(ctx, `
UPDATE link_commands
SET staged_outcome = $2, staged_event_number = $3, push_result = $4
WHERE id = $1`, id, outcome, int64(watermark), command.pushResult); err != nil {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: outboxTopic, Key: machineID, Change: store.Saved})
	})
}

type commandToSettle struct {
	// runnerTooOld tells that the command was withheld because this runner would do something else.
	runnerTooOld       bool
	id                 string
	kind               CommandKind
	payload            []byte
	attempt            int64
	expiresAt          time.Time
	stagedOutcome      SettlementOutcome
	stagedWatermark    *uint64
	pushResult         []byte
	pushInstallationID *int64
	gitRemote          bool
}

// readCommandsToSettle closes the query before a settlement hook can use the transaction.
func readCommandsToSettle(ctx context.Context, tx *store.Tx, selection string, args ...any) ([]commandToSettle, error) {
	rows, err := tx.Query(ctx, `
SELECT id, action, payload, attempt, expires_at, coalesce(staged_outcome, ''), staged_event_number, push_result, push_installation_id,
       requires_git_remote
FROM link_commands
`+selection, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (commandToSettle, error) {
		var command commandToSettle
		err := row.Scan(&command.id, &command.kind, &command.payload, &command.attempt, &command.expiresAt,
			&command.stagedOutcome, &command.stagedWatermark, &command.pushResult, &command.pushInstallationID, &command.gitRemote)
		return command, err
	})
}

// finishCommand writes the terminal row before dispatching its hook under the machine lock.
func (s *State) finishCommand(ctx context.Context, tx *store.Tx, machineID string, pending commandToSettle, outcome SettlementOutcome, watermark *uint64, resultStream string) error {
	return s.finishCommandWithCause(ctx, tx, machineID, pending, outcome, watermark, resultStream, ordinarySettlement)
}

type settlementCause uint8

const (
	ordinarySettlement settlementCause = iota
	admissionRepairSettlement
)

func (cause settlementCause) deferForAgentStarts(kind CommandKind) bool {
	switch kind {
	case CommandStartAgent, CommandPrompt, CommandSteer, CommandCancelTurn, CommandMakeRepository:
		return cause == admissionRepairSettlement
	default:
		return false
	}
}

func (s *State) finishCommandWithCause(ctx context.Context, tx *store.Tx, machineID string, pending commandToSettle, outcome SettlementOutcome, watermark *uint64, resultStream string, cause settlementCause) error {
	query := `
UPDATE link_commands
SET outcome = $2, finished_at = clock_timestamp(), payload = NULL,
    staged_outcome = NULL, staged_event_number = NULL, push_result = NULL, push_installation_id = NULL
WHERE id = $1 AND outcome IS NULL`
	if outcome != OutcomeDone && outcome != OutcomeFailed {
		pending.pushResult = nil
	}
	args := []any{pending.id, outcome}
	if resultStream != "" {
		query += `
  AND sent_stream_id = $3 AND attempt = $4 AND dispatched`
		args = append(args, resultStream, pending.attempt)
	} else if outcome == OutcomeHistoryRestored && (pending.kind == "scan_harnesses" || pending.kind == "restart") {
		query = `
UPDATE link_commands
SET outcome = $2, finished_at = sampled.finished_at, payload = NULL,
    staged_outcome = NULL, staged_event_number = NULL,
    failed_request_until = sampled.finished_at + $3::interval
FROM (SELECT clock_timestamp() AS finished_at) AS sampled
WHERE id = $1 AND outcome IS NULL`
		lifetime := pgtype.Interval{Microseconds: s.failedRequestLifetime.Microseconds(), Valid: true}
		args = append(args, lifetime)
	}
	tag, err := tx.Exec(ctx, query, args...)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if len(pending.pushResult) != 0 {
		if _, err := tx.Exec(ctx, `UPDATE link_commands SET push_result = $2 WHERE id = $1`, pending.id, pending.pushResult); err != nil {
			return err
		}
	}
	// Both immediate and covered results pass here, so a missing required owner rolls back either one.
	if s.commandSettled[pending.kind] == nil {
		if requiredSettlement(pending.kind) {
			return errMissingPartOwner
		}
		return nil
	}
	command := new(linkv1.Command)
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(pending.payload, command); err != nil || command.GetAction() == nil {
		return errStoredCommand
	}
	command.Id = pending.id
	command.Attempt = uint32(pending.attempt)
	command.ExpiresAt = timestamppb.New(pending.expiresAt)
	var push *linkv1.PushBranchResult
	if len(pending.pushResult) != 0 {
		push = new(linkv1.PushBranchResult)
		if err := proto.Unmarshal(pending.pushResult, push); err != nil {
			return errStoredCommand
		}
	}
	return s.dispatchSettlement(ctx, tx, pending.kind, Settlement{
		MachineID:           machineID,
		Command:             command,
		Outcome:             outcome,
		LastEventNumber:     watermark,
		PushBranch:          push,
		PushInstallationID:  pending.pushInstallationID,
		DeferForAgentStarts: cause.deferForAgentStarts(pending.kind),
		RunnerTooOld:        pending.runnerTooOld,
	})
}

// lockCommandStream checks the stream while holding the machine lock for the write.
func (s *State) lockCommandStream(ctx context.Context, tx *store.Tx, machineID, streamID string) (machines.Machine, error) {
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err == machines.ErrNoMachine {
		return machines.Machine{}, ErrUnknownMachine
	}
	if err != nil {
		return machines.Machine{}, err
	}
	s.locked(ctx, machineID)
	if err := checkCurrentStream(ctx, tx, machineID, streamID); err != nil {
		return machines.Machine{}, err
	}
	return machine, nil
}

func commandOutcome(outcome linkv1.CommandOutcome) SettlementOutcome {
	switch outcome {
	case linkv1.CommandOutcome_COMMAND_OUTCOME_DONE:
		return OutcomeDone
	case linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED:
		return OutcomeExpired
	case linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED:
		return OutcomeUnsupported
	case linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED:
		return OutcomeInterrupted
	default:
		return OutcomeFailed
	}
}

// ReplaceCommand settles one action that has no result yet as timed out, so that its owner can
// queue another in its place. With expiredOnly, it leaves an action that a stream can still
// deliver. A later result of the settled action changes nothing. The caller holds the machine lock.
func (s *State) ReplaceCommand(ctx context.Context, tx *store.Tx, machineID, id string, expiredOnly bool) error {
	commands, err := readCommandsToSettle(ctx, tx, `
WHERE machine_id = $1 AND id = $2 AND outcome IS NULL AND staged_outcome IS NULL AND (NOT $3 OR expires_at <= clock_timestamp())`,
		machineID, id, expiredOnly)
	if err != nil || len(commands) == 0 {
		return err
	}
	return s.finishCommand(ctx, tx, machineID, commands[0], OutcomeTimedOut, nil, "")
}
