package mockups

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A list waits about fifteen minutes for its preview. It counts its own turns and not the time, because a
// pause holds the list.
const (
	previewWait     = 10 * time.Second
	maxPreviewWaits = 90
	// The team hears of the preview at the first wait, and again about every five minutes.
	previewReminder = 30
)

const previewStopped = "A sample-data preview stopped, and queued lists of drawings wait for it. " +
	"Start it again with start_import_preview and the same name, command and port. The lists then go on by themselves. Do not submit them again. Preview: "

// uiPreviewDown says that the preview of a list does not run now. A restart of the runner ends every preview,
// and this says nothing about the states of the list.
type uiPreviewDown struct {
	reply   *pb.CallToolResponse
	preview string // Empty while the preview starts.
}

func (*uiPreviewDown) Error() string { return "The preview of the interface list is not running." }

func waitsForPreview(reply *pb.CallToolResponse, starting bool) *uiPreviewDown {
	if starting {
		return &uiPreviewDown{reply: reply}
	}
	failure := reply.GetRefusal().GetPreviewFailure()
	switch failure.GetReason() {
	case web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED, web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED:
		return &uiPreviewDown{reply: reply, preview: failure.GetPreviewId()}
	}
	return nil
}

// askForPreview tells the lead that starts the preview: the Import lead for a preview of its own, and otherwise
// the lead of the list's team. Only the list that waited longest speaks, so that several lists ask once.
func (s *Service) askForPreview(ctx context.Context, tx *store.Tx, l *uiList, down *uiPreviewDown, waits int) error {
	if down.preview == "" || waits%previewReminder != 0 || s.options.UINotice == nil {
		return nil
	}
	rows, err := tx.Query(ctx, "SELECT "+listColumns+" FROM ui_lists WHERE project_id=$1 AND status='queued' AND id<>$2", l.project, l.id)
	if err != nil {
		return err
	}
	others, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (other uiList, err error) {
		err = other.scan(row)
		return other, err
	})
	if err != nil {
		return err
	}
	for _, other := range others {
		if other.progress.PreviewWaits > waits && (other.team == l.team || other.input.Preview == down.preview) {
			return nil
		}
	}
	var machine, lead string
	if err := tx.QueryRow(ctx, `SELECT machine_id,id FROM agents WHERE id=coalesce((SELECT b.agent_id FROM import_preview_launches b
 JOIN projects p ON p.lead_agent_id=b.agent_id WHERE b.preview_id=$1),$2)`, down.preview, l.team).Scan(&machine, &lead); err != nil {
		return err
	}
	return s.options.UINotice(ctx, tx, machine, lead, previewStopped+down.preview+".")
}
