package board

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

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

func uiMeasures(ctx context.Context, q querier, project string, extras *web.ImportExtras, out *web.GetImportProgressResponse, requiredFile string, digest []byte, final bool) error {
	const kind = web.ImportPart_IMPORT_PART_INTERFACE
	owners := map[string]bool{}
	for _, cell := range extras.GetCells() {
		if cell.Part == kind && cell.Timing == web.ImportExtraChoice_TIMING_NOW {
			owners[cell.Component] = true
		}
	}
	rows, err := q.Query(ctx, `SELECT i.cell,i.item_key,i.source_path,i.route,i.design_path,i.current_digest,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL,
 i.checked AND i.placement_ok AND i.interaction_ok AND i.visual_ok FROM ui_item_proofs i JOIN projects p ON p.repository_id=i.repository_id
 WHERE p.id=$1 AND i.inventory_project=p.id ORDER BY i.cell,i.item_key`, project)
	if err != nil {
		return err
	}
	defer rows.Close()
	var screens, components uiCounts
	for rows.Next() {
		var owner, key, source, route, file string
		var validDigest []byte
		var drawn, passed bool
		if err := rows.Scan(&owner, &key, &source, &route, &file, &validDigest, &drawn, &passed); err != nil {
			return err
		}
		if !owners[owner] || source != "" && progressComponent(extras, kind, path.Dir(source)) != owner {
			continue
		}
		if final {
			passed = passed && requiredFile != "" && bytes.Equal(validDigest, digest)
		}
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
	empty, _, err := checkedEmptyCells(ctx, q, project, extras)
	if err != nil {
		return err
	}
	for _, cell := range empty {
		out.Parts = append(out.Parts, emptyPart(cell))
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

func registeredUIDrawing(ctx context.Context, q querier, project string) (string, uint32, []byte, error) {
	// Separate design assignments (including a .pen original) may be
	// registered later. Only the newest revision of this drawing counts.
	var body, digest []byte
	var file string
	var revision uint32
	err := q.QueryRow(ctx, `SELECT d.record,d.content_digest,d.design_path,d.revision
 FROM design_file_revisions d JOIN projects p ON p.repository_id=d.repository_id
 WHERE p.id=$1 AND d.design_path<>'' AND EXISTS (
 SELECT 1 FROM ui_items i WHERE i.repository_id=d.repository_id AND i.inventory_project=p.id AND i.design_path=d.design_path)
 ORDER BY d.revision DESC LIMIT 1`, project).Scan(&body, &digest, &file, &revision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil, err
	}
	var design link.RecordDesignRequest
	if proto.Unmarshal(body, &design) != nil || design.File != file || design.Commit == "" || len(digest) != sha256.Size {
		return "", 0, nil, nil
	}
	return file, revision, digest, nil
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
	if len(nowInterface(extras)) == 0 {
		return "", nil
	}
	if skipped, err := previewsRefused(ctx, q, project); err != nil || skipped {
		return "", err
	}
	uncaptured, err := missingInterface(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	if gap := uncaptured.uncaptured().gap(extras); gap != "" {
		return gap, nil
	}
	open, draws, err := openCells(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	if len(open) > 0 {
		return open[0].reason, nil
	}
	if !draws {
		return "", nil
	}
	file, revision, digest, err := registeredUIDrawing(ctx, q, project)
	if err != nil {
		return "", err
	}
	items, err := interfaceItems(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	items = slices.DeleteFunc(items, func(i interfaceItem) bool {
		return i.drawn && i.checked && i.passedOnce && file != "" && i.file == file && bytes.Equal(i.validDigest, digest)
	})
	if len(items) == 0 {
		return "", nil
	}
	return finalDrawingGap(file, revision, items), nil
}

// maxNamedChecks bounds the text of the states that the Import lead still has to check. A message to an
// agent holds 32 KiB. The next message names the states that did not fit.
const maxNamedChecks = 16 << 10

// finalDrawingGap tells the Import lead which states have no passed check on the registered drawing. Only
// the Import lead can check the states of every team after their sprints ended, and check_ui_item needs
// the exact key. The revision makes a repeated gap on a later drawing a new message.
func finalDrawingGap(file string, revision uint32, items []interfaceItem) string {
	if file == "" {
		return "The selected interface needs a registered drawing. Commit the shared drawing and register it with record_design. Studio will name any states that still need a check."
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Revision %d of the registered drawing %s has states without a valid passing check. ", revision, file)
	out.WriteString("If the shared drawing changed or you registered a different drawing, commit and register the current one with record_design first. Use the updated list. ")
	out.WriteString("For the current revision, start a preview of your own with start_import_preview and run check_ui_item with its preview_id, a new list_id and states with key only, in the order below. Send up to 128 states at once and wait for the completion notice. Capture a state without a drawing first. Do not start a team for this. ")
	fmt.Fprintf(&out, "%d states:", len(items))
	for n, item := range items {
		line := " " + item.key + " " + item.label()
		if !item.drawn {
			line += " without a drawing"
		}
		if out.Len()+len(line) > maxNamedChecks {
			fmt.Fprintf(&out, " and %d more, which Studio names after these.", len(items)-n)
			break
		}
		if n < len(items)-1 {
			line += ";"
		} else {
			line += "."
		}
		out.WriteString(line)
	}
	return out.String()
}
