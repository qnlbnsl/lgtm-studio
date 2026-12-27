package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"google.golang.org/protobuf/proto"
)

// maxNamedScreens bounds the missing screens and states in one saved remainder. The counts stay exact.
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

// An interfaceRemainder is what the selected interface lacks of the agreed mockups.
type interfaceRemainder struct {
	screens []agreedScreen
	// states belong to screens that have a captured route.
	states []agreedState
}

// An agreedState is a state of an agreed screen in the mockup record.
type agreedState struct {
	// name is the screen's identifier, a slash and the state's name.
	name  string
	cells []string
	// declared tells that a state of a route shows it but was not captured and checked yet.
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

// missingInterface compares the screens that the teams' inventories agreed for the interface cells on
// Now, and the states of these screens in the mockup record, with the routes and states of the
// application. A registered mockup alone is no import of its screen, and a route of another
// application is not either.
func missingInterface(ctx context.Context, q querier, project string, extras *web.ImportExtras) (interfaceRemainder, error) {
	var none interfaceRemainder
	agreed, err := agreedScreens(ctx, q, project, extras)
	if err != nil {
		return none, err
	}
	agreed = slices.DeleteFunc(agreed, func(s agreedScreen) bool { return len(s.cells) == 0 })
	if len(agreed) == 0 {
		return none, nil
	}
	states, err := agreedStates(ctx, q, project, agreed)
	if err != nil {
		return none, err
	}
	position := map[string]int{}
	for i, s := range agreed {
		position[s.id] = i
	}
	rows, err := q.Query(ctx, `SELECT i.cell,i.source_path,i.screen_ids,i.state,i.agreed_states,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL,
 i.checked AND i.placement_ok AND i.interaction_ok AND i.visual_ok
 FROM ui_items i JOIN projects p ON p.repository_id=i.repository_id
 WHERE p.id=$1 AND i.inventory_project=p.id AND i.route<>'' AND i.screen_ids<>''`, project)
	if err != nil {
		return none, err
	}
	defer rows.Close()
	captured, shown := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var cell, source, screens, state, others string
		var drawn, passed bool
		if err := rows.Scan(&cell, &source, &screens, &state, &others, &drawn, &passed); err != nil {
			return none, err
		}
		if source != "" && progressComponent(extras, web.ImportPart_IMPORT_PART_INTERFACE, path.Dir(source)) != cell {
			continue
		}
		var renamed []string
		if others != "" {
			if err := json.Unmarshal([]byte(others), &renamed); err != nil {
				return none, err
			}
		}
		for id := range strings.SplitSeq(screens, ",") {
			at, found := position[id]
			if !found || !slices.Contains(agreed[at].cells, cell) {
				continue
			}
			captured[id] = captured[id] || drawn
			agreed[at].declared = true
			if i := shownState(states[id], renamed, id+"/"+state); i >= 0 {
				s := &states[id][i]
				s.declared = true
				shown[s.name] = shown[s.name] || drawn && passed
			}
		}
	}
	if err := rows.Err(); err != nil {
		return none, err
	}
	rows.Close()
	var missing interfaceRemainder
	for _, s := range agreed {
		if !captured[s.id] {
			missing.screens = append(missing.screens, s)
			continue
		}
		for _, state := range states[s.id] {
			if !shown[state.name] {
				missing.states = append(missing.states, state)
			}
		}
	}
	if len(missing.states) == 0 {
		return missing, nil
	}
	statements, err := readStatements(ctx, q, project)
	if err != nil {
		return none, err
	}
	missing.states = slices.DeleteFunc(missing.states, func(s agreedState) bool { return stateExcluded(statements, s.name) })
	return missing, nil
}

// shownState returns the one agreed state of a screen that a state of a route shows, or -1. A mapping
// comes before the state's own name, so a capture never counts for two agreed states of the screen.
func shownState(states []agreedState, mapped []string, own string) int {
	for _, name := range mapped {
		if i := slices.IndexFunc(states, func(s agreedState) bool { return s.name == name }); i >= 0 {
			return i
		}
	}
	if i := slices.IndexFunc(states, func(s agreedState) bool { return s.name == own }); i >= 0 {
		return i
	}
	return slices.IndexFunc(states, func(s agreedState) bool { return strings.EqualFold(s.name, own) })
}

// agreedStates returns the states of the agreed screens by screen. They are the states in the mockup
// record and those that a correction of the record left out.
func agreedStates(ctx context.Context, q querier, project string, agreed []agreedScreen) (map[string][]agreedState, error) {
	var raw []byte
	err := q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record link.RecordMocksRequest
	if err := proto.Unmarshal(raw, &record); err != nil {
		return nil, err
	}
	states := map[string][]agreedState{}
	add := func(screen, state string) {
		if at := slices.IndexFunc(agreed, func(s agreedScreen) bool { return s.id == screen }); at >= 0 {
			states[screen] = append(states[screen], agreedState{name: screen + "/" + state, cells: agreed[at].cells})
		}
	}
	for _, screen := range record.Screens {
		for _, state := range screen.States {
			add(screen.Id, state.Name)
		}
	}
	for _, state := range record.OmittedStates {
		add(state.ScreenId, state.Name)
	}
	return states, nil
}

// stateExcluded reports whether the owner left a state out. The exclusion names the state on a line
// that begins with [state:screen/state]. A proposal that still waits for the owner excludes nothing.
func stateExcluded(statements map[int]statementRow, name string) bool {
	for _, s := range statements {
		if !s.Exclusion || s.Removed || s.Pending {
			continue
		}
		for line := range strings.SplitSeq(s.Text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "[state:"+name+"]") {
				return true
			}
		}
	}
	return false
}

// gap names the missing screens and states for a refusal or a finding.
func (r interfaceRemainder) gap(extras *web.ImportExtras) string {
	several := len(nowInterface(extras)) > 1
	list := func(count int, one func(int) (string, []string)) string {
		const shown = 5
		var names []string
		for i := range min(count, shown) {
			name, cells := one(i)
			// The path matters only where several applications are selected.
			if several {
				name += " (" + pathList(cells) + ")"
			}
			names = append(names, name)
		}
		text := strings.Join(names, ", ")
		if more := count - shown; more > 0 {
			text += fmt.Sprintf(" and %d more", more)
		}
		return text
	}
	var gaps []string
	if len(r.screens) > 0 {
		gaps = append(gaps, "Declare and capture the routes of all agreed screens, with their screen_ids in record_ui_inventory. Screens without a captured route: "+
			list(len(r.screens), func(i int) (string, []string) { return r.screens[i].id, r.screens[i].cells })+".")
	}
	if len(r.states) > 0 {
		gaps = append(gaps, "Capture and check a separate application state for each agreed state of a screen, and name it in agreed_states where the names differ. A state that a later mockup record left out stays agreed. A new name counts for the same state only when the record_mocks call that introduces it gives the earlier name as renamed_from. Only an exclusion that the owner agreed, with a line beginning [state:"+r.states[0].name+"], leaves a state out. Agreed states without a checked capture: "+
			list(len(r.states), func(i int) (string, []string) { return r.states[i].name, r.states[i].cells })+".")
	}
	return strings.Join(gaps, " ")
}

// addTo records the first missing screens and states for the next session.
func (r interfaceRemainder) addTo(left *link.ImportRemainder) {
	left.MissingScreenCount, left.MissingStateCount = uint32(len(r.screens)), uint32(len(r.states))
	for _, s := range r.screens[:min(len(r.screens), maxNamedScreens)] {
		left.MissingScreens = append(left.MissingScreens, s.id)
	}
	for _, s := range r.states[:min(len(r.states), maxNamedScreens)] {
		left.MissingStates = append(left.MissingStates, s.name)
	}
}

// lastInterfaceGap names what the team of the reviewed sprint has to add to the interface, when it is the
// last sprint that can do so. Without this finding, a delivery would ask for the same review again and again.
func lastInterfaceGap(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) (string, error) {
	var number int
	var last bool
	if err := q.QueryRow(ctx, `SELECT coalesce((SELECT number FROM sprints WHERE id=$2),0),
 NOT EXISTS(SELECT 1 FROM sprints WHERE project_id=$1 AND id<>$2 AND phase_id<>'done')`, project, sprint).Scan(&number, &last); err != nil || !last {
		return "", err
	}
	return sprintInterfaceGap(ctx, q, project, number, checks)
}

// sprintInterfaceGap names the open interface work that belongs to the team of one sprint: the agreed
// screens and states without a capture, and the paths that nobody declared. A path belongs to the sprints
// whose requirement covers it, and without one to every sprint that draws. The registration of the shared
// drawing and the checks against it belong to the Import lead, so they are no finding against a team.
//
// The delivery reopens a review only for such a gap, and the same function decides the review. So a
// reopened review never passes unchanged.
func sprintInterfaceGap(ctx context.Context, q querier, project string, number int, checks []*acceptance.Check) (string, error) {
	var raw string
	var allowed bool
	// Without the owner's permission for previews no team can capture anything.
	if err := q.QueryRow(ctx, `SELECT coalesce(import_extras,''),EXISTS(SELECT 1 FROM import_options WHERE project_id=$1 AND setup_policy IN ('prepare','manual'))
 FROM projects WHERE id=$1`, project).Scan(&raw, &allowed); err != nil || !allowed || raw == "" {
		return "", err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil || len(nowInterface(extras)) == 0 {
		return "", err
	}
	draws := drawsInterface(checks)
	if draws {
		missing, err := missingInterface(ctx, q, project, extras)
		if err != nil {
			return "", err
		}
		if gap := missing.gap(extras); gap != "" {
			return gap, nil
		}
	}
	open, _, err := openCells(ctx, q, project, extras)
	if err != nil || len(open) == 0 {
		return "", err
	}
	owners, err := interfaceOwners(ctx, q, project)
	if err != nil {
		return "", err
	}
	for _, c := range open {
		if slices.Contains(owners[c.cell], number) || draws && len(owners[c.cell]) == 0 {
			return c.reason, nil
		}
	}
	return "", nil
}

// interfaceOwners returns the numbers of the requirements that declare each interface path. A sprint has
// the number of its requirement, and an amendment belongs to the requirement that it replaces.
func interfaceOwners(ctx context.Context, q querier, project string) (map[string][]int, error) {
	items, err := readStatements(ctx, q, project)
	if err != nil {
		return nil, err
	}
	scopes := map[int]string{}
	for n, item := range items {
		scopes[n] = item.Scope
	}
	amended, err := importItems(items)
	if err != nil {
		return nil, err
	}
	owners := map[string][]int{}
	for n, item := range items {
		if item.Pending || item.Exclusion || item.Dropped || item.Removed {
			continue
		}
		for _, from := range append([]int32{int32(n)}, amended[n]...) {
			scope, err := importscope.DecodeScope(scopes[int(from)])
			if err != nil {
				return nil, err
			}
			for _, cell := range scope.GetCells() {
				if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE && !slices.Contains(owners[cell.Component], n) {
					owners[cell.Component] = append(owners[cell.Component], n)
				}
			}
		}
	}
	return owners, nil
}

func drawsInterface(checks []*acceptance.Check) bool {
	return slices.ContainsFunc(checks, func(c *acceptance.Check) bool {
		return designTarget(c) != "" || acceptance.Tag(c, "screen") != "" || acceptance.Tag(c, "screens") != "" || acceptance.Tag(c, "components") != ""
	})
}
