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
	// paths are the interface paths that the inventories name for the screen. An inventory without
	// paths leaves the screen to every selected path.
	paths []string
	// cells are those paths that are interface cells on Now.
	cells []string
	// declared tells that a route names the screen but has no capture yet.
	declared bool
}

// agreedScreens returns the screens of the latest inventory of every sprint with their paths. It is
// empty for a completed import.
func agreedScreens(ctx context.Context, q querier, project string, extras *web.ImportExtras) ([]agreedScreen, error) {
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
		named, _ := inventoryScreenPaths(text)
		for _, id := range inventoryScreens(text) {
			at, found := position[id]
			if !found {
				at = len(agreed)
				position[id] = at
				agreed = append(agreed, agreedScreen{id: id})
			}
			paths := named[id]
			if len(paths) == 0 {
				paths = every
			}
			agreed[at].paths = append(agreed[at].paths, paths...)
		}
	}
	for i := range agreed {
		paths := slices.Compact(slices.Sorted(slices.Values(agreed[i].paths)))
		agreed[i].paths = paths
		agreed[i].cells = slices.DeleteFunc(slices.Clone(paths), func(cell string) bool { return !now[cell] })
	}
	return agreed, nil
}

// AgreedPathConflict explains which screens of a route the inventories give to another path than the
// interface cell of the route. It is empty when they agree. An identifier that no inventory holds is
// no conflict, because a route can be declared before its inventory.
func AgreedPathConflict(ctx context.Context, q querier, project string, extras *web.ImportExtras, cell string, ids []string) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	agreed, err := agreedScreens(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	for _, s := range agreed {
		if slices.Contains(ids, s.id) && !slices.Contains(s.paths, cell) {
			return fmt.Sprintf("In the agreed inventory, screen %s belongs to %s, not to %s. Name it on the route of that path. Nothing was saved.", s.id, pathList(s.paths), cell), nil
		}
	}
	return "", nil
}

// pathList names the first two paths and counts the others.
func pathList(paths []string) string {
	text := strings.Join(paths[:min(len(paths), 2)], " or ")
	if more := len(paths) - 2; more > 0 {
		text += fmt.Sprintf(" or %d more", more)
	}
	return text
}

// missingScreens compares the screens that the teams' inventories agreed for the interface cells on
// Now with the captured routes. A registered mockup alone is no import of its screen, and a route of
// another application is not either.
func missingScreens(ctx context.Context, q querier, project string, extras *web.ImportExtras) ([]agreedScreen, error) {
	agreed, err := agreedScreens(ctx, q, project, extras)
	if err != nil {
		return nil, err
	}
	agreed = slices.DeleteFunc(agreed, func(s agreedScreen) bool { return len(s.cells) == 0 })
	if len(agreed) == 0 {
		return nil, nil
	}
	position := map[string]int{}
	for i, s := range agreed {
		position[s.id] = i
	}
	rows, err := q.Query(ctx, `SELECT i.cell,i.source_path,i.screen_ids,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL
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
		if source != "" && progressComponent(extras, web.ImportPart_IMPORT_PART_INTERFACE, path.Dir(source)) != cell {
			continue
		}
		for id := range strings.SplitSeq(screens, ",") {
			at, found := position[id]
			if !found || !slices.Contains(agreed[at].cells, cell) {
				continue
			}
			captured[id] = captured[id] || drawn
			agreed[at].declared = true
		}
	}
	return slices.DeleteFunc(agreed, func(s agreedScreen) bool { return captured[s.id] }), rows.Err()
}

// screenGap names the missing screens for a refusal or a finding.
func screenGap(missing []agreedScreen, extras *web.ImportExtras) string {
	if len(missing) == 0 {
		return ""
	}
	const shown = 5
	several := len(nowInterface(extras)) > 1
	var names []string
	for _, s := range missing[:min(len(missing), shown)] {
		name := s.id
		// The path matters only where several applications are selected.
		if several {
			name += " (" + pathList(s.cells) + ")"
		}
		names = append(names, name)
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
	return screenGap(missing, extras), err
}

func drawsInterface(checks []*acceptance.Check) bool {
	return slices.ContainsFunc(checks, func(c *acceptance.Check) bool {
		return designTarget(c) != "" || acceptance.Tag(c, "screen") != "" || acceptance.Tag(c, "screens") != "" || acceptance.Tag(c, "components") != ""
	})
}
