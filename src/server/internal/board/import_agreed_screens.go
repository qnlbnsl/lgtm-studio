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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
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
	// sprints are the numbers of the sprints whose inventory names the screen.
	sprints []int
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
	// captured tells that only the check on the final drawing is missing.
	captured bool
	// screen and sprints name the agreed screen and the sprints whose inventory names it.
	screen  string
	sprints []int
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
	rows, err := q.Query(ctx, `SELECT s.number,coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),'')
 FROM sprints s JOIN projects p ON p.id=s.project_id WHERE p.id=$1 AND p.import_status<>$2 ORDER BY s.number`, project, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE))
	if err != nil {
		return nil, err
	}
	type stored struct {
		Number int
		Text   string
	}
	inventories, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stored])
	if err != nil {
		return nil, err
	}
	var agreed []agreedScreen
	position := map[string]int{}
	for _, inventory := range inventories {
		text := inventory.Text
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
			agreed[at].sprints = append(agreed[at].sprints, inventory.Number)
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
				s.captured = s.captured || drawn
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
			states[screen] = append(states[screen], agreedState{name: screen + "/" + state, cells: agreed[at].cells, screen: screen, sprints: agreed[at].sprints})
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

// uncaptured leaves out the states that only need another check on the drawing.
func (r interfaceRemainder) uncaptured() interfaceRemainder {
	r.states = slices.DeleteFunc(slices.Clone(r.states), func(s agreedState) bool { return s.captured })
	return r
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
	gap, err := sprintInterfaceGap(ctx, q, project, sprint, number, checks)
	if gap != "" || err != nil {
		return gap, err
	}
	return uncheckedByTeam(ctx, q, project, sprint)
}

// sprintInterfaceGap names the open interface work that only the team of one sprint can finish: its declared
// states and the agreed screens and states of its inventory without a capture, and the paths that nobody
// declared. A path belongs to the sprints whose requirement covers it, and without one to every sprint that
// draws. What another team or the Import lead declared is no finding against this team, and neither is a
// captured state that lost its check after a change to the drawing. The Import lead checks the final drawing.
//
// The delivery reopens a review only for such a gap, and the same function decides the review. So a
// reopened review never passes unchanged.
func sprintInterfaceGap(ctx context.Context, q querier, project, sprint string, number int, checks []*acceptance.Check) (string, error) {
	extras, err := capturedInterface(ctx, q, project)
	if err != nil || extras == nil {
		return "", err
	}
	items, err := interfaceItems(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	holds, err := declaringTeams(ctx, q, project, sprint)
	if err != nil {
		return "", err
	}
	missing, err := missingInterface(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	// The team that declared a route declares its states too. Before a declaration, and after its team
	// was deleted, the inventory decides.
	mine := func(id string, sprints []int) bool {
		held := false
		for _, item := range items {
			if !slices.Contains(item.screens, id) || !holds.active(item.team) {
				continue
			}
			if holds.own[item.team] {
				return true
			}
			held = true
		}
		return !held && slices.Contains(sprints, number)
	}
	missing = missing.uncaptured()
	missing.screens = slices.DeleteFunc(missing.screens, func(s agreedScreen) bool { return !mine(s.id, s.sprints) })
	missing.states = slices.DeleteFunc(missing.states, func(s agreedState) bool { return !mine(s.screen, s.sprints) })
	if gap := missing.gap(extras); gap != "" {
		return gap, nil
	}
	if gap := stateList("Capture and check the declared states without a drawing: ", items, func(i interfaceItem) bool { return holds.own[i.team] && !i.drawn }); gap != "" {
		return gap, nil
	}
	open, _, err := openCells(ctx, q, project, extras)
	if err != nil || len(open) == 0 {
		return "", err
	}
	owners, err := interfaceOwners(ctx, q, project)
	if err != nil {
		return "", err
	}
	draws := drawsInterface(checks)
	for _, c := range open {
		if slices.Contains(owners[c.cell], number) || draws && len(owners[c.cell]) == 0 {
			return c.reason, nil
		}
	}
	return "", nil
}

// uncheckedByTeam names the captured states that the team of a sprint never brought to a passed check,
// although it can check them now. A state with a component of another team waits for the check of that
// component, so it stays with the Import lead.
func uncheckedByTeam(ctx context.Context, q querier, project, sprint string) (string, error) {
	extras, err := capturedInterface(ctx, q, project)
	if err != nil || extras == nil {
		return "", err
	}
	items, err := interfaceItems(ctx, q, project, extras)
	if err != nil {
		return "", err
	}
	holds, err := declaringTeams(ctx, q, project, sprint)
	if err != nil {
		return "", err
	}
	open := map[string]bool{}
	byKey := map[string]interfaceItem{}
	for _, item := range items {
		byKey[item.key] = item
	}
	for _, item := range items {
		if !holds.own[item.team] || !item.drawn || item.passedOnce {
			continue
		}
		var raw []byte
		if err := q.QueryRow(ctx, "SELECT i.capture FROM ui_items i JOIN projects p ON p.repository_id=i.repository_id WHERE p.id=$1 AND i.item_key=$2", project, item.key).Scan(&raw); err != nil {
			return "", err
		}
		var capture struct {
			Script *struct {
				Instances []struct {
					Key string `json:"key"`
				} `json:"instances"`
			}
		}
		if json.Unmarshal(raw, &capture) != nil || capture.Script == nil {
			continue
		}
		open[item.key] = !slices.ContainsFunc(capture.Script.Instances, func(i struct {
			Key string `json:"key"`
		}) bool {
			master := byKey[i.Key]
			return !holds.own[master.team] && !(master.checked && master.passedOnce)
		})
	}
	gap := stateList("Run check_ui_item with a list_id and states with key only until each of these captured states passes: ", items, func(i interfaceItem) bool { return open[i.key] })
	if gap == "" {
		return "", nil
	}
	// Without a running preview the team cannot check anything.
	failure, err := previews.SprintFailure(ctx, q, project, sprint)
	if err != nil || failure != nil {
		return "", err
	}
	return gap, nil
}

// capturedInterface returns the saved Extras when they select an interface that agents can capture. It is
// nil without the owner's permission for previews.
func capturedInterface(ctx context.Context, q querier, project string) (*web.ImportExtras, error) {
	var raw string
	var allowed bool
	if err := q.QueryRow(ctx, `SELECT coalesce(import_extras,''),EXISTS(SELECT 1 FROM import_options WHERE project_id=$1 AND setup_policy IN ('prepare','manual'))
 FROM projects WHERE id=$1`, project).Scan(&raw, &allowed); err != nil || !allowed || raw == "" {
		return nil, err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil || len(nowInterface(extras)) == 0 {
		return nil, err
	}
	return extras, nil
}

// An interfaceItem is one declared state of a component or a route in a selected path.
type interfaceItem struct {
	key, cell, team, name string
	route                 bool
	// screens are the agreed screens of the route, and agreed the agreed states that this state shows
	// under another name.
	screens, agreed []string
	// passedOnce records the last result since capture. checked tells whether it still
	// applies to this state, including across saves that proved the state unchanged.
	drawn, checked, passedOnce bool
	file                       string
	validDigest                []byte
}

// label names the state for an agent.
func (i interfaceItem) label() string {
	text := i.name + " (" + i.cell
	if len(i.agreed) > 0 {
		text += ", agreed as " + strings.Join(i.agreed, " and ")
	}
	return text + ")"
}

// interfaceItems returns the declared states of the selected paths, components first, because a screen
// can only be checked after its components.
func interfaceItems(ctx context.Context, q querier, project string, extras *web.ImportExtras) ([]interfaceItem, error) {
	const kind = web.ImportPart_IMPORT_PART_INTERFACE
	rows, err := q.Query(ctx, `SELECT i.item_key,i.cell,i.source_path,i.inventory_team,i.component_name,i.route,i.state,i.screen_ids,i.agreed_states,
 i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL,i.checked,i.placement_ok AND i.interaction_ok AND i.visual_ok,i.design_path,i.current_digest
 FROM ui_item_proofs i JOIN projects p ON p.repository_id=i.repository_id
 WHERE p.id=$1 AND i.inventory_project=p.id ORDER BY CASE WHEN i.route='' THEN 0 ELSE 1 END,i.cell,i.component_name,i.route,i.state`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []interfaceItem
	for rows.Next() {
		var i interfaceItem
		var source, component, route, state, screens, agreed string
		if err := rows.Scan(&i.key, &i.cell, &source, &i.team, &component, &route, &state, &screens, &agreed, &i.drawn, &i.checked, &i.passedOnce, &i.file, &i.validDigest); err != nil {
			return nil, err
		}
		if !importInterfaceOwner(extras, i.cell) || source != "" && progressComponent(extras, kind, path.Dir(source)) != i.cell {
			continue
		}
		i.route, i.name = route != "", component+route+" · "+state
		if screens != "" {
			i.screens = strings.Split(screens, ",")
		}
		if agreed != "" {
			if err := json.Unmarshal([]byte(agreed), &i.agreed); err != nil {
				return nil, err
			}
		}
		items = append(items, i)
	}
	return items, rows.Err()
}

// stateList names at most five of the chosen states and counts the others.
func stateList(text string, items []interfaceItem, chosen func(interfaceItem) bool) string {
	const shown = 5
	var names []string
	count := 0
	for _, item := range items {
		if !chosen(item) {
			continue
		}
		if count++; count <= shown {
			names = append(names, item.label())
		}
	}
	if count == 0 {
		return ""
	}
	text += strings.Join(names, ", ")
	if more := count - shown; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text + "."
}

// interfaceTeams are the teams of an import that can hold declared states.
type interfaceTeams struct {
	// all are the teams with a sprint, and own those of the sprint in question.
	all, own map[string]bool
}

// active reports whether a declaration still has a holder. The empty team is the Import lead.
func (t interfaceTeams) active(team string) bool { return team == "" || t.all[team] }

func declaringTeams(ctx context.Context, q querier, project, sprint string) (interfaceTeams, error) {
	t := interfaceTeams{all: map[string]bool{}, own: map[string]bool{}}
	rows, err := q.Query(ctx, "SELECT id,$2=ANY(sprint_ids) FROM teams WHERE project_id=$1 AND NOT deleted AND cardinality(sprint_ids)>0", project, sprint)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var own bool
		if err := rows.Scan(&id, &own); err != nil {
			return t, err
		}
		t.all[id] = true
		if own {
			t.own[id] = true
		}
	}
	return t, rows.Err()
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
