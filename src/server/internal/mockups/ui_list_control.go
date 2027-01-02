package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Protect lists from before the first-turn marker as well. A staged upload,
// result or capture receipt can have committed ahead of the progress cursor.
const uiListTouched = `(l.last_turn<>0 OR l.staged<>0
 OR EXISTS (SELECT 1 FROM ui_list_results r WHERE r.list_id=l.id)
 OR EXISTS (SELECT 1 FROM tool_call_receipts t WHERE t.agent_id=l.agent_id AND t.call_id=l.id))`

func (s *Service) controlUIList(ctx context.Context, tx *store.Tx, c caller, role, tool string, in agentactions.UIList) (*pb.CallToolResponse, error) {
	if role != "lead" && role != "team_lead" {
		return uiRefusal(errUIScope)
	}
	if extras, err := uiScope(ctx, tx, c, role); err != nil || extras == nil {
		return uiRefusal(err)
	}
	const scope = ` FROM ui_lists l WHERE l.project_id=$1 AND l.tool=$2 AND ($3='lead' OR l.team_id=$4)`
	reply := func(data string) (*pb.CallToolResponse, error) {
		return &pb.CallToolResponse{Result: &pb.CallToolResponse_Openpencil{Openpencil: &pb.OpenPencilResult{ResultJson: data}}}, nil
	}
	if in.Queued {
		// IDs are local to the submitting agent. Never return capture scripts,
		// screenshots, or failure details belonging to another team.
		const page = 32
		rows, err := tx.Query(ctx, "SELECT "+listColumns+","+uiListTouched+","+uiListWaitingForLead+scope+` AND status='queued' AND id>$5 ORDER BY id LIMIT 33`, c.projectID, tool, role, c.agent, in.Cursor)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []any{}
		result := map[string]any{}
		var cursor string
		for rows.Next() {
			if len(items) == page {
				result["next_cursor"] = cursor
				break
			}
			var l uiList
			var touched bool
			if err := l.scan(rows, &touched, &l.waitingForLead); err != nil {
				return nil, err
			}
			cursor = l.id
			item := map[string]any{"list_id": l.input.ID, "agent_id": l.agent, "team_id": l.team, "status": l.status, "total": len(l.input.States), "done": l.done(), "cancellable": !touched && !l.progress.Started && l.done() == 0}
			if l.waitingForLead {
				item["wait"] = uiLeadWait
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		result["queued"] = items
		data, _ := json.Marshal(result)
		return reply(string(data))
	}
	target := in.Agent
	if target == "" {
		target = c.agent
	}
	var l uiList
	var touched bool
	err := l.scan(tx.QueryRow(ctx, "SELECT "+listColumns+","+uiListTouched+scope+` AND agent_id=$5 AND list_id=$6`, c.projectID, tool, role, c.agent, target, in.ID), &touched)
	if errors.Is(err, pgx.ErrNoRows) {
		return uiRefusal(errUIScope)
	}
	if err != nil {
		return nil, err
	}
	if l.status == "cancelled" || l.status == "cancel_notice" {
		return reply(l.account(0))
	}
	if l.status != "queued" || touched || l.progress.Started || l.done() != 0 {
		return previewUnavailable("Only a queued batch that has not started can be cancelled."), nil
	}
	// The worker may claim the row after our read. Compete on the same
	// progress value and never lock a second machine in the caller's turn.
	l.status = "cancelled"
	if target != c.agent {
		l.status = "cancel_notice"
	}
	tag, err := tx.Exec(ctx, "UPDATE ui_lists SET status=$2,ready_at=clock_timestamp() WHERE id=$1 AND status='queued' AND progress=$3 AND start_id=$4", l.id, l.status, l.original, l.start)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return previewUnavailable("The batch changed. Check the queue again."), nil
	}
	return reply(l.account(0))
}

// Running outside the lead's call keeps the notice and its receipt atomic
// without holding the lead's machine while taking the submitter's lock.
func (s *Service) sendCancellation(ctx context.Context, l *uiList) error {
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE ui_lists SET status='cancelled' WHERE id=$1 AND status='cancel_notice'", l.id)
		if err != nil || tag.RowsAffected() == 0 || s.options.UINotice == nil {
			return err
		}
		err = s.options.UINotice(ctx, tx, l.machine, l.agent, l.account(0))
		if errors.Is(err, machines.ErrNoMachine) {
			return nil
		}
		return err
	})
	if err == nil {
		return nil
	}
	// A temporary delivery failure rolled the notice back. Give other
	// projects a turn before retrying it, including after a restart.
	delay := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE ui_lists SET ready_at=$2 WHERE id=$1 AND status='cancel_notice'", l.id, time.Now().Add(30*time.Second))
		return err
	})
	return errors.Join(err, delay)
}
