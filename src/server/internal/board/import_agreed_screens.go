package board

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
)

// maxNamedScreens bounds the missing screens in one saved remainder. The count stays exact.
const maxNamedScreens = 64

// An agreedScreen is a screen of a team's inventory that no captured route shows.
type agreedScreen struct {
	id string
	// cells are the interface cells on Now that the inventory gives the screen to.
	cells []string
	// declared tells that a route names the screen but has no capture yet.
	declared bool
}

// missingScreens compares the screens that the teams' inventories agreed for the interface cells on
// Now with the captured routes. A registered mockup alone is no import of its screen.
func missingScreens(ctx context.Context, q querier, project string, extras *web.ImportExtras) ([]agreedScreen, error) {
	const kind = web.ImportPart_IMPORT_PART_INTERFACE
	now := map[string]bool{}
	var every []string
	for _, cell := range nowInterface(extras) {
		now[cell.Component] = true
		every = append(every, cell.Component)
	}
	if len(now) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `SELECT coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),'')
 FROM sprints s JOIN projects p ON p.id=s.project_id WHERE p.id=$1 AND p.import_status<>$2 ORDER BY s.number`, project, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
	if err != nil {
		return nil, err
	}
	inventories, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var agreed []agreedScreen
	position := map[string]int{}
	for _, text := range inventories {
		// An inventory without usable paths leaves its screens to every selected cell.
		paths, _ := inventoryScreenPaths(text)
		for _, id := range inventoryScreens(text) {
			cells := every
			if len(paths[id]) > 0 {
				cells = slices.DeleteFunc(slices.Clone(paths[id]), func(cell string) bool { return !now[cell] })
			}
			if len(cells) == 0 {
				continue
			}
			at, found := position[id]
			if !found {
				at = len(agreed)
				position[id] = at
				agreed = append(agreed, agreedScreen{id: id})
			}
			agreed[at].cells = slices.Compact(slices.Sorted(slices.Values(slices.Concat(agreed[at].cells, cells))))
		}
	}
	if len(agreed) == 0 {
		return nil, nil
	}
	rows, err = q.Query(ctx, `SELECT i.cell,i.source_path,i.screen_ids,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL
 FROM ui_items i JOIN projects p ON p.repository_id=i.repository_id
 WHERE p.id=$1 AND i.inventory_project=p.id AND i.route<>'' AND i.screen_ids<>''`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	captured := map[string]bool{}
	for rows.Next() {
		var cell, source, screens string
		var drawn bool
		if err := rows.Scan(&cell, &source, &screens, &drawn); err != nil {
			return nil, err
		}
		if !now[cell] || source != "" && progressComponent(extras, kind, path.Dir(source)) != cell {
			continue
		}
		for id := range strings.SplitSeq(screens, ",") {
			captured[id] = captured[id] || drawn
			if at, found := position[id]; found {
				agreed[at].declared = true
			}
		}
	}
	return slices.DeleteFunc(agreed, func(s agreedScreen) bool { return captured[s.id] }), rows.Err()
}

// screenGap names the missing screens for a refusal or a finding.
func screenGap(missing []agreedScreen) string {
	if len(missing) == 0 {
		return ""
	}
	const shown = 5
	var names []string
	for _, s := range missing[:min(len(missing), shown)] {
		names = append(names, s.id)
	}
	list := strings.Join(names, ", ")
	if more := len(missing) - shown; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return "Declare and capture the routes of all agreed screens, with their screen_ids in record_ui_inventory. Screens without a captured route: " + list + "."
}

// addMissingScreens records the first missing screens for the next session.
func addMissingScreens(left *link.ImportRemainder, missing []agreedScreen) {
	left.MissingScreenCount = uint32(len(missing))
	for _, s := range missing[:min(len(missing), maxNamedScreens)] {
		left.MissingScreens = append(left.MissingScreens, s.id)
	}
}

// lastInterfaceGap names the missing screens when the reviewed sprint is the last one that can
// still capture them. Without this finding, a delivery would ask for the same review again and again.
func lastInterfaceGap(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) (string, error) {
	if !drawsInterface(checks) {
		return "", nil
	}
	var raw string
	var last bool
	// Without the owner's permission for previews no team can capture anything.
	if err := q.QueryRow(ctx, `SELECT coalesce(import_extras,''),NOT EXISTS(SELECT 1 FROM sprints WHERE project_id=$1 AND id<>$2 AND phase_id<>'done')
 AND EXISTS(SELECT 1 FROM import_options WHERE project_id=$1 AND setup_policy IN ('prepare','manual')) FROM projects WHERE id=$1`, project, sprint).Scan(&raw, &last); err != nil || !last || raw == "" {
		return "", err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil || len(nowInterface(extras)) == 0 {
		return "", err
	}
	missing, err := missingScreens(ctx, q, project, extras)
	return screenGap(missing), err
}

func drawsInterface(checks []*acceptance.Check) bool {
	return slices.ContainsFunc(checks, func(c *acceptance.Check) bool {
		return designTarget(c) != "" || acceptance.Tag(c, "screen") != "" || acceptance.Tag(c, "screens") != "" || acceptance.Tag(c, "components") != ""
	})
}
