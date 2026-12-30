package agents

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// sendNowReference marks the thread item of a waiting override. The thread only exposes task,
// statement and attachment references. The waiting row controls when this marker takes effect.
const sendNowReference = "send-now"

// promptWaitingMessage opens the next turn and enqueues its Prompt in the same write.
func (s *Service) promptWaitingMessage(ctx context.Context, tx *store.Tx, agentID, startID string, ended int64) (bool, error) {
	return s.releaseWaiting(ctx, tx, agentID, startID, ended, false)
}

// releaseWaiting is the one path that opens a waiting message's turn. usageDecided is true when
// the caller has just read the account's usage in the same write and found it not out, so that
// one reading decides (issue 134). Send now keeps its priority when the message waits for usage.
func (s *Service) releaseWaiting(ctx context.Context, tx *store.Tx, agentID, startID string, ended int64, usageDecided bool) (bool, error) {
	// A start that the owner asked to stop opens no queued turn. Issue 134, review round 1.
	var stopping bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE agent_id = $1 AND start_id = $2
    AND NOT unknown_start AND owner_requested_by IS NOT NULL)`, agentID, startID).Scan(&stopping); err != nil || stopping {
		return false, err
	}
	if step, err := idleReleaseOf(ctx, tx, agentID); err != nil {
		return false, err
	} else if step != "" {
		var machineID string
		if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID); err != nil {
			return false, err
		}
		return false, s.wakeIdle(ctx, tx, machineID, agentID, true)
	}
	// The next turn of an account that is out of usage waits for its reset, and the messages that
	// wait are held for it, also through a restart. Issue 134.
	if !usageDecided {
		out, err := s.accountOutOfUsage(ctx, tx, agentID)
		if err != nil {
			return false, err
		}
		if out {
			_, err := tx.Exec(ctx, `
UPDATE agent_waiting_messages SET usage_held = true WHERE agent_id = $1 AND start_id = $2 AND NOT dispatched AND NOT usage_held`,
				agentID, startID)
			return false, err
		}
	}
	var item int64
	var text, machineID, origin string
	var post *string
	var references []string
	var repeat bool
	err := tx.QueryRow(ctx, `
SELECT w.item, t.text, a.machine_id, t.message_references, w.sends > 0, t.origin,t.post_id
FROM agent_waiting_messages w
JOIN thread_items t ON t.agent_id = w.agent_id AND t.number = w.item
JOIN agents a ON a.id = w.agent_id
WHERE w.agent_id = $1 AND w.start_id = $2 AND w.item <> $3 AND NOT w.dispatched AND a.handoff_mode IS NULL
ORDER BY ($4 = ANY(t.message_references)) DESC, w.item LIMIT 1`, agentID, startID, ended, sendNowReference).Scan(&item, &text, &machineID, &references, &repeat, &origin, &post)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if s.WorkerBoard != nil {
		ok, err := pendingItem(ctx, tx, agentID, uint64(item))
		if err != nil {
			return false, err
		}
		if !ok {
			if _, _, err := giveUpMessage(ctx, tx, agentID, startID, item, false, undeliveredReplaced); err != nil {
				return false, err
			}
			return s.releaseWaiting(ctx, tx, agentID, startID, ended, usageDecided)
		}
	}
	if s.modelPolicy != nil && (origin != "owner" || post != nil) {
		binding, err := s.modelPolicy.MessageBinding(ctx, tx, agentID, uint64(item))
		if err == nil {
			_, err = s.modelPolicy.ValidateContinuation(ctx, tx, binding)
		}
		if errors.Is(err, modelpolicy.ErrAssignment) {
			if post != nil {
				out, err := s.modelPolicy.ValidateWake(ctx, tx, *post, agentID)
				if err != nil {
					return false, err
				}
				if out.Refusal == 0 && out.Validation == nil && modelpolicy.SameAssignment(binding, out.Binding) {
					current, err := s.modelPolicy.Binding(ctx, tx, agentID)
					if err != nil && !errors.Is(err, modelpolicy.ErrAssignment) {
						return false, err
					}
					if current.GetActiveLaunchId() == startID && modelpolicy.SameAssignment(current, binding) {
						return false, nil
					}
				}
			}
			if _, _, err = giveUpMessage(ctx, tx, agentID, startID, item, false, undeliveredReplaced); err != nil {
				return false, err
			}
			return s.releaseWaiting(ctx, tx, agentID, startID, ended, usageDecided)
		}
		if err != nil {
			return false, err
		}
	}

	var files []*linkv1.MessageAttachment
	if slices.ContainsFunc(references, func(ref string) bool { return strings.HasPrefix(ref, attachmentReferencePrefix) }) {
		files, err = waitingMessageAttachments(ctx, tx, agentID, startID, item)
		if err != nil {
			return false, err
		}
	}
	if err := s.beginMessageTurn(ctx, tx, agentID, startID, item); err != nil {
		return false, err
	}
	if repeat {
		// An earlier prompt of the message may have reached the program (keepWithheldPrompt).
		text = sentRepeatLine + "\n" + text
	}
	var dispatchOrder uint64
	if err := tx.QueryRow(ctx, "SELECT state_thread_revision FROM agents WHERE id = $1", agentID).Scan(&dispatchOrder); err != nil {
		return false, err
	}
	// A program that did not take the request for a closing report receives the same request again.
	closing, _, err := s.closingTurn(ctx, tx, agentID, item)
	if err != nil {
		return false, err
	}
	if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: agentID, StartId: startID, Turn: uint64(item), Text: text, Attachments: files,
			DispatchOrder: dispatchOrder, ClosingRequestId: closing.ID,
		}},
	}, s.messageCommandTTL(files)); err != nil {
		return false, err
	}
	// The prompt owns delivery now. Keep the row for its MessageDelivered report. The dispatch is
	// one send of the message's budget (messageSendLimit).
	_, err = tx.Exec(ctx, "UPDATE agent_waiting_messages SET dispatched = true, sends = sends + 1 WHERE agent_id = $1 AND item = $2 AND start_id = $3",
		agentID, item, startID)
	return true, err
}

// waitingMessageAttachments reads the files bound to the pending message, in their stored order.
func waitingMessageAttachments(ctx context.Context, tx *store.Tx, agentID, startID string, item int64) ([]*linkv1.MessageAttachment, error) {
	rows, err := tx.Query(ctx, `
SELECT id, name, size, sha256, media_type, kind
FROM attachments
WHERE agent_id = $1 AND sent_start_id = $2 AND sent_item = $3
ORDER BY sent_position`, agentID, startID, item)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*linkv1.MessageAttachment, error) {
		file := new(linkv1.MessageAttachment)
		var kind string
		if err := row.Scan(&file.AttachmentId, &file.Name, &file.Size, &file.Sha256, &file.MediaType, &kind); err != nil {
			return nil, err
		}
		file.Kind = linkv1.AttachmentKind_ATTACHMENT_KIND_FILE
		if kind == "image" {
			file.Kind = linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE
		}
		return file, nil
	})
}
