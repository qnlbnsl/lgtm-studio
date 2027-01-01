package mockups

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The progress reader never needs the screenshot, fonts or drawing document.
type placementCounts struct {
	Linked, Overrides uint32
}

type placementEvidence struct {
	placementCounts
	Questions []familyEvidence
}
type familyEvidence struct {
	ID, Reason, Source string
	Count              int
}

func captureEvidence(key string, c *uiCapture, counts *placementCounts) ([]byte, error) {
	e := placementEvidence{}
	if counts != nil {
		if counts.Overrides > counts.Linked {
			return nil, errMachineReply
		}
		e.placementCounts = *counts
	}
	var questions []*pb.ImportQuestion
	if len(c.Questions) > 0 && json.Unmarshal(c.Questions, &questions) != nil {
		return nil, errMachineReply
	}
	if len(questions) > 0 {
		var rows []*pb.ImportObservation
		if json.Unmarshal(c.Observations, &rows) != nil {
			return nil, errMachineReply
		}
		sources := map[string]string{}
		for _, r := range rows {
			sources[r.GetPath()] = r.GetSource()
		}
		for _, q := range questions {
			if q == nil || q.Id == "" || len(q.Id) > 128 || len(q.Reason) > 128 {
				return nil, errMachineReply
			}
			group := familyEvidence{ID: q.Id, Reason: q.Reason}
			for _, o := range q.Occurrences {
				if o.GetItem() != key {
					continue
				}
				group.Count++
				if group.Source == "" {
					group.Source = sources[o.Path]
				}
			}
			if group.Count != 0 {
				e.Questions = append(e.Questions, group)
			}
		}
	}
	return json.Marshal(e)
}

// CompositionProgress merges groups by the runner's source and shape key.
// One observation alone is insufficient to label an unknown part a repeat.
func CompositionProgress(ctx context.Context, tx *store.ReadTx, project string, out *web.GetImportProgressResponse) error {
	return compositionProgress(ctx, tx, project, out)
}

func compositionProgress(ctx context.Context, tx querier, project string, out *web.GetImportProgressResponse) error {
	if slices.ContainsFunc(out.LeftOut, func(item *web.ImportLeftOut) bool { return item.GetKind() == "interface" }) {
		return nil
	}
	extras, err := projects.ImportExtras(ctx, tx, project)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT item_key,cell,source_path,composition,blocked_composition FROM ui_items
 WHERE inventory_project=$1 AND source_commit<>'' AND (composition IS NOT NULL OR blocked_composition IS NOT NULL) ORDER BY item_key`, project)
	if err != nil {
		return err
	}
	defer rows.Close()
	groups := map[string]*web.ImportUnresolvedFamily{}
	count := map[string]int{}
	for rows.Next() {
		var key, cell, path string
		var data, blocked []byte
		if err = rows.Scan(&key, &cell, &path, &data, &blocked); err != nil {
			return err
		}
		if !selectedUI(extras, cell, path) {
			continue
		}
		var e placementEvidence
		if data != nil {
			if err = json.Unmarshal(data, &e); err != nil {
				return err
			}
		}
		// A blocked attempt has no drawing. Keep the counts from the saved
		// file, but use only the questions from the most recent capture.
		if blocked != nil {
			var latest placementEvidence
			if err = json.Unmarshal(blocked, &latest); err != nil {
				return err
			}
			e.Questions = latest.Questions
		}
		out.LinkedOccurrences += e.Linked
		out.LocalOverrides += e.Overrides
		for _, g := range e.Questions {
			f := groups[g.ID]
			if f == nil {
				f = &web.ImportUnresolvedFamily{Id: g.ID, Reason: g.Reason, Source: g.Source}
				groups[g.ID] = f
			}
			count[g.ID] += g.Count
			if len(f.Screens) < 64 && (len(f.Screens) == 0 || f.Screens[len(f.Screens)-1] != key) {
				f.Screens = append(f.Screens, key)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		f := groups[id]
		if f.Reason != "repeated" || count[id] > 1 {
			out.UnresolvedFamilies = append(out.UnresolvedFamilies, f)
		}
	}
	return nil
}
