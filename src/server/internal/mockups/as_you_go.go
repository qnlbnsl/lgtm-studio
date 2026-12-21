package mockups

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func originalEntry(req *link.ReadDesignRecordRequest) string {
	if req.ScreenId != nil {
		return "screen:" + req.GetScreenId()
	}
	return "component:" + req.GetComponentId()
}

// The isolated browser finishes outside the tool transaction. Only a lead's
// unchanged, committed laptop preview can become the original. A subsequent
// inspection of the changed screen must never replace that image.
func saveOriginal(ctx context.Context, db *store.Store, key previewAttempt, t target, req *link.ReadDesignRecordRequest, record *link.RecordMocksRequest, image []byte) error {
	if db == nil || t.projectID == "" || !req.Screenshot || len(image) == 0 || req.GetViewport() == "phone" || len(req.Clicks) > 0 || hasStyleOptions(req) || req.PreviewId != nil {
		return nil
	}
	return db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		d, err := importscope.ForWork(ctx, tx, t.projectID)
		if err != nil || !d.Screens {
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id=$1 AND a.active_turn=$2
 AND a.project_id=$3 AND a.role IN ('lead','team_lead') AND a.state='working'
 AND (SELECT max(revision) FROM mockup_revisions WHERE scope=$4)=$5)`, key.agent, key.turn, t.projectID, t.key(), key.revision).Scan(&current); err != nil || !current {
			return err
		}
		entry := originalEntry(req)
		var sources []string
		for _, o := range d.Originals(record) {
			if o.Entry == entry && o.State == req.GetState() {
				sources = append(sources, o.Source)
			}
		}
		if len(sources) == 0 {
			return nil
		}
		paths, err := json.Marshal(sources)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO import_screen_captures(import_id,source_paths,entry,state_name,source_commit,jpeg)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, d.Import, string(paths), entry, req.GetState(), record.Commit, image)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: d.Import, Change: store.Saved})
	})
}

// A later work project can inspect the first image without opening a
// browser on the edited checkout. The repository comes from the caller.
func readOriginal(ctx context.Context, q querier, t target, req *link.ReadDesignRecordRequest) (*link.CallToolResponse, error) {
	if _, err := previewSelection(req); err != nil || len(req.Clicks) > 0 || req.GetViewport() == "phone" || hasStyleOptions(req) {
		return toolRefusal(errInvalid)
	}
	d, err := importscope.ForWork(ctx, q, t.projectID)
	if err != nil {
		return nil, err
	}
	if !d.Screens {
		return toolRefusal(errMissingPath)
	}
	var image []byte
	var paths, commit string
	err = q.QueryRow(ctx, `SELECT source_paths,source_commit,jpeg FROM import_screen_captures
 WHERE import_id=$1 AND entry=$2 AND state_name=$3`, d.Import, originalEntry(req), req.GetState()).Scan(&paths, &commit, &image)
	if errors.Is(err, pgx.ErrNoRows) {
		return toolRefusal(errMissingPath)
	}
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(map[string]any{"source_paths": json.RawMessage(paths), "commit": commit})
	if err != nil {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &link.ReadDesignRecordResult{Revision: 1, Fragment: string(data), ScreenshotJpeg: image}}}, nil
}
