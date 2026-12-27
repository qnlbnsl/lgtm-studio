package board

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"path"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"google.golang.org/protobuf/proto"
)

// The inventory key includes the state. Each repository row has exactly
// one owning cell, even when several screens use the same component.
type uiCounts struct{ total, drawn, passed int }

func (n *uiCounts) add(drawn, passed bool) {
	n.total++
	if drawn {
		n.drawn++
		if passed {
			n.passed++
		}
	}
}
func (n uiCounts) measures() (*web.ImportMeasure, *web.ImportMeasure) {
	return measure(n.drawn, n.total, n.total > 0), measure(n.passed, n.total, n.total > 0)
}

func uiMeasures(ctx context.Context, q querier, project string, extras *web.ImportExtras, out *web.GetImportProgressResponse, requiredFile string, digest []byte) error {
	const kind = web.ImportPart_IMPORT_PART_INTERFACE
	owners := map[string]bool{}
	for _, cell := range extras.GetCells() {
		if cell.Part == kind && cell.Timing == web.ImportExtraChoice_TIMING_NOW {
			owners[cell.Component] = true
		}
	}
	rows, err := q.Query(ctx, `SELECT i.cell,i.item_key,i.source_path,i.route,i.design_path,i.checked_digest,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL,
 i.checked AND i.placement_ok AND i.interaction_ok AND i.visual_ok FROM ui_items i JOIN projects p ON p.repository_id=i.repository_id
 WHERE p.id=$1 AND i.inventory_project=p.id ORDER BY i.cell,i.item_key`, project)
	if err != nil {
		return err
	}
	defer rows.Close()
	var screens, components uiCounts
	for rows.Next() {
		var owner, key, source, route, file string
		var checked []byte
		var drawn, passed bool
		if err := rows.Scan(&owner, &key, &source, &route, &file, &checked, &drawn, &passed); err != nil {
			return err
		}
		if !owners[owner] || source != "" && progressComponent(extras, kind, path.Dir(source)) != owner {
			continue
		}
		passed = passed && requiredFile != "" && bytes.Equal(checked, digest)
		drawn = drawn && file != "" && (requiredFile == "" || file == requiredFile)
		part := &web.ImportProgressPart{Component: owner, Capability: kind, Directory: owner}
		var one uiCounts
		one.add(drawn, passed)
		if route != "" {
			screens.add(drawn, passed)
			part.ScreenId = key
			part.ScreensRecorded, part.ScreensVerified = one.measures()
		} else {
			components.add(drawn, passed)
			part.ComponentId = key
			part.ComponentsRecorded, part.ComponentsVerified = one.measures()
		}
		out.Parts = append(out.Parts, part)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	empty, err := emptyCells(ctx, q, project, "")
	if err != nil {
		return err
	}
	for _, e := range empty {
		if owners[e.Cell] {
			out.Parts = append(out.Parts, emptyPart(e.Cell))
		}
	}
	missing, err := missingInterface(ctx, q, project, extras)
	if err != nil {
		return err
	}
	absent := func(id string, cells []string) {
		screens.add(false, false)
		var none uiCounts
		none.add(false, false)
		for _, cell := range cells {
			part := &web.ImportProgressPart{Component: cell, Capability: kind, Directory: cell, ScreenId: id}
			part.ScreensRecorded, part.ScreensVerified = none.measures()
			out.Parts = append(out.Parts, part)
		}
	}
	// A declared state of a route already counts above.
	for _, screen := range missing.screens {
		if !screen.declared {
			absent(screen.id, screen.cells)
		}
	}
	for _, state := range missing.states {
		if !state.declared {
			absent(state.name, state.cells)
		}
	}
	out.ScreensRecorded, out.ScreensVerified = screens.measures()
	out.ComponentsRecorded, out.ComponentsVerified = components.measures()
	return nil
}

func registeredUIDrawing(ctx context.Context, q querier, project string) (string, []byte, error) {
	// Separate design assignments (including a .pen original) may be
	// registered later. Only the newest revision of this drawing counts.
	var body, digest []byte
	var file string
	err := q.QueryRow(ctx, `SELECT d.record,d.content_digest,d.design_path
 FROM design_file_revisions d JOIN projects p ON p.repository_id=d.repository_id
 WHERE p.id=$1 AND d.design_path<>'' AND EXISTS (
 SELECT 1 FROM ui_items i WHERE i.repository_id=d.repository_id AND i.inventory_project=p.id AND i.design_path=d.design_path)
 ORDER BY d.revision DESC LIMIT 1`, project).Scan(&body, &digest, &file)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	var design link.RecordDesignRequest
	if proto.Unmarshal(body, &design) != nil || design.File != file || design.Commit == "" || len(digest) != sha256.Size {
		return "", nil, nil
	}
	return file, digest, nil
}

// Delivery is the first point at which all teams' drawing work must
// coexist in the same registered file. Do not block an earlier partial sprint.
func uiDeliveryGap(ctx context.Context, q querier, project string) (string, error) {
	var raw string
	if err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1", project).Scan(&raw); err != nil {
		return "", err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return "", err
	}
	missing := map[string]bool{}
	for _, cell := range extras.GetCells() {
		if cell.Timing == web.ImportExtraChoice_TIMING_NOW && cell.Part == web.ImportPart_IMPORT_PART_INTERFACE {
			missing[cell.Component] = true
		}
	}
	if len(missing) == 0 {
		return "", nil
	}
	if skipped, err := previewsRefused(ctx, q, project); err != nil || skipped {
		return "", err
	}
	uncaptured, err := missingInterface(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	if gap := uncaptured.gap(extras); gap != "" {
		return gap, nil
	}
	empty, err := emptyCells(ctx, q, project, "")
	if err != nil {
		return "", err
	}
	for _, e := range empty {
		delete(missing, e.Cell)
	}
	if len(missing) == 0 {
		return "", nil
	}
	file, digest, err := registeredUIDrawing(ctx, q, project)
	if err != nil {
		return "", err
	}
	if file == "" {
		return "The selected interface needs a registered drawing.", nil
	}
	var out web.GetImportProgressResponse
	if err := uiMeasures(ctx, q, project, extras, &out, file, digest); err != nil {
		return "", err
	}
	for _, part := range out.Parts {
		if isEmptyPart(part) {
			continue
		}
		if part.ScreensVerified.GetCount()+part.ComponentsVerified.GetCount() != 1 {
			return "The interface in " + part.Component + " still has undrawn states or checks from a different drawing.", nil
		}
		delete(missing, part.Component)
	}
	for _, cell := range extras.Cells {
		if missing[cell.Component] {
			return "The selected interface in " + cell.Component + " has no drawing inventory. Declare its components and routes with record_ui_inventory, or give nothing_to_draw the reason why it has none.", nil
		}
	}
	return "", nil
}
