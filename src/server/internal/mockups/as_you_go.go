package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func originalEntry(req *link.ReadDesignRecordRequest) string {
	if req.ScreenId != nil {
		return "screen:" + req.GetScreenId()
	}
	return "component:" + req.GetComponentId()
}

// Acquire overlapping source keys in the same order when two projects
// capture the same page with their components listed in a different order.
func originalMappings(d importscope.Deferred, record *link.RecordMocksRequest, entry, state string) []importscope.Original {
	mappings := slices.DeleteFunc(d.Originals(record), func(o importscope.Original) bool {
		return o.Entry != entry || o.State != state
	})
	slices.SortFunc(mappings, func(a, b importscope.Original) int {
		return strings.Compare(a.Source, b.Source)
	})
	return slices.Compact(mappings)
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
		if err != nil || !d.Has(web.ImportPart_IMPORT_PART_INTERFACE) {
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id=$1 AND a.active_turn=$2
 AND a.project_id=$3 AND a.role IN ('lead','team_lead') AND a.state='working'
 AND (SELECT max(revision) FROM mockup_revisions WHERE scope=$4)=$5)`, key.agent, key.turn, t.projectID, t.key(), key.revision).Scan(&current); err != nil || !current {
			return err
		}
		entry := originalEntry(req)
		imageID := sha256.Sum256(image)
		added := false
		for _, o := range originalMappings(d, record, entry, req.GetState()) {
			// Both paths can exceed the database's index key limit. The first
			// capture for this exact mapping survives later edits and commits.
			mapping := sha256.Sum256([]byte(o.Entry + "\x00" + o.State + "\x00" + o.Page + "\x00" + o.Source))
			tag, err := tx.Exec(ctx, `INSERT INTO import_screen_sources
 (import_id,mapping_sha256,entry,state_name,page_path,source_path,source_commit,image_sha256)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (import_id,mapping_sha256) DO NOTHING`,
				d.Import, mapping[:], o.Entry, o.State, o.Page, o.Source, record.Commit, imageID[:])
			if err != nil {
				return err
			}
			added = added || tag.RowsAffected() > 0
		}
		if !added {
			return nil
		}
		// The deferred foreign key lets a repeat preview finish without
		// storing an unused image. All new sources share this one capture.
		if _, err := tx.Exec(ctx, `INSERT INTO import_screen_captures(import_id,image_sha256,jpeg)
 VALUES($1,$2,$3) ON CONFLICT (import_id,image_sha256) DO NOTHING`, d.Import, imageID[:], image); err != nil {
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
	if !d.Has(web.ImportPart_IMPORT_PART_INTERFACE) {
		return toolRefusal(errMissingPath)
	}
	entry, state := originalEntry(req), req.GetState()
	current, err := selectMock(ctx, q, t.key(), "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	wanted := originalMappings(d, current.record, entry, state)

	// Without a local mapping a later project sees the first original.
	// With one, prefer the newest source added to this page, so a reused
	// screen name cannot hide the image that admitted the new source.
	query := `SELECT page_path,source_path,source_commit,image_sha256
 FROM import_screen_sources WHERE import_id=$1 AND entry=$2 AND state_name=$3 ORDER BY position`
	if len(wanted) > 0 {
		query += " DESC"
	}
	rows, err := q.Query(ctx, query, d.Import, entry, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var imageID []byte
	var commit, page string
	var paths []string
	for rows.Next() {
		o := importscope.Original{Entry: entry, State: state}
		var sourceCommit string
		var id []byte
		if err := rows.Scan(&o.Page, &o.Source, &sourceCommit, &id); err != nil {
			return nil, err
		}
		if len(wanted) > 0 && !slices.Contains(wanted, o) {
			continue
		}
		if imageID == nil {
			imageID, commit, page = id, sourceCommit, o.Page
		}
		// Equal image bytes can be verified at different commits. Only
		// report source paths that belong to the returned commit and page.
		if sourceCommit == commit && o.Page == page && bytes.Equal(imageID, id) {
			paths = append(paths, o.Source)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if imageID == nil {
		return toolRefusal(errMissingPath)
	}
	var image []byte
	if err := q.QueryRow(ctx, "SELECT jpeg FROM import_screen_captures WHERE import_id=$1 AND image_sha256=$2", d.Import, imageID).Scan(&image); err != nil {
		return nil, err
	}
	data, err := json.Marshal(map[string]any{"source_paths": paths, "commit": commit})
	if err != nil {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &link.ReadDesignRecordResult{Revision: 1, Fragment: string(data), ScreenshotJpeg: image}}}, nil
}
