package mockups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// Resolve ownership before looking at selection. A deferred nested cell
// cannot be imported through a selected parent.
func uiSourceCell(extras *web.ImportExtras, source string) *web.ImportExtraChoice {
	if source == "" {
		return nil
	}
	var match *web.ImportExtraChoice
	for _, cell := range extras.GetCells() {
		if cell.Part != web.ImportPart_IMPORT_PART_INTERFACE {
			continue
		}
		if cell.Component == "Root" && !strings.Contains(source, "/") || strings.HasPrefix(source, cell.Component+"/") {
			if match == nil || len(cell.Component) > len(match.Component) {
				match = cell
			}
		}
	}
	return match
}

func uiOwner(extras *web.ImportExtras, source string) string {
	match := uiSourceCell(extras, source)
	if match.GetTiming() != web.ImportExtraChoice_TIMING_NOW {
		return ""
	}
	return match.Component
}

const (
	// maxUIItems bounds one declaration, and maxUIPage the states of one reply.
	maxUIItems = 1024
	maxUIPage  = 128
	// A page usually holds at most uiPageBytes. The states of a single component or route may take
	// uiIdentityBytes, because they are never divided.
	uiPageBytes     = 32 << 10
	uiIdentityBytes = 56 << 10
)

// uiDeclaration is a checked declaration: the states to draw and check, and the components and
// routes to retire.
type uiDeclaration struct {
	items, gone []*link.UiItem
	// screens holds the agreed screens that each route shows.
	screens map[string]string
	// agreed holds the agreed states that an item shows under another name, by the item's key.
	agreed map[string][]string
	// problem names the limit that the declaration exceeds. An invalid declaration has neither
	// items nor a problem.
	problem string
}

// A component follows its file and symbol. A route follows its product even
// when the source file that defines it moves.
func uiIdentity(cell, source, name, route string) string {
	if route != "" {
		return "\x00" + cell + "\x00" + route
	}
	return source + "\x00" + name
}

func uiInventory(extras *web.ImportExtras, req *link.RecordUiInventoryRequest) uiDeclaration {
	selected := false
	for _, cell := range extras.GetCells() {
		if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE && cell.Timing == web.ImportExtraChoice_TIMING_NOW && cell.Component == req.Cell {
			selected = true
		}
	}
	if !selected || req.Cell == "" {
		return uiDeclaration{}
	}
	out := uiDeclaration{screens: map[string]string{}, agreed: map[string][]string{}}
	seen := map[string]bool{}
	valid := func(s string) bool {
		return len(s) > 0 && len(s) <= 160 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
	}
	add := func(source, name, route string, states []string) bool {
		identity := uiIdentity(req.Cell, source, name, route)
		if seen[identity] {
			return false
		}
		seen[identity] = true
		if len(states) == 0 {
			out.gone = append(out.gone, &link.UiItem{SourcePath: source, Name: name, Route: route})
			return true
		}
		var size int
		for _, state := range states {
			digest := sha256.Sum256([]byte(identity + "\x00" + state))
			key := hex.EncodeToString(digest[:])
			if !valid(state) || seen[key] {
				return false
			}
			seen[key] = true
			item := &link.UiItem{Key: key, SourcePath: source, Name: name, Route: route, State: state}
			size += proto.Size(item) + 32
			out.items = append(out.items, item)
		}
		if len(states) > maxUIPage || size > uiIdentityBytes {
			out.problem = fmt.Sprintf("%s has too many or too long states for one reply. A component or route holds at most %d states and %d KiB. Nothing was saved.", name+route, maxUIPage, uiIdentityBytes>>10)
		}
		return true
	}
	for _, c := range req.Components {
		if !validPath(c.GetSourcePath()) || uiOwner(extras, c.SourcePath) != req.Cell || !valid(c.Name) || !add(c.SourcePath, c.Name, "", c.States) {
			return uiDeclaration{}
		}
	}
	for _, s := range req.Screens {
		route := s.GetRoute()
		if route == "" || !validPath(s.SourcePath) || uiOwner(extras, s.SourcePath) != req.Cell {
			return uiDeclaration{}
		}
		if _, err := liveRoute(&link.ReadDesignRecordRequest{PreviewId: proto.String("inventory"), Route: &route}); err != nil || !add(s.SourcePath, "", route, s.States) {
			return uiDeclaration{}
		}
		if len(s.ScreenIds) > importlimits.Screens || slices.ContainsFunc(s.ScreenIds, func(id string) bool { return !screenID.MatchString(id) }) {
			return uiDeclaration{}
		}
		out.screens[route] = strings.Join(s.ScreenIds, ",")
		for _, agreed := range s.AgreedStates {
			at := slices.IndexFunc(out.items, func(item *link.UiItem) bool { return item.Route == route && item.State == agreed.GetState() })
			if at < 0 || !slices.Contains(s.ScreenIds, agreed.ScreenId) || !valid(agreed.AgreedState) {
				return uiDeclaration{}
			}
			key := out.items[at].Key
			if slices.ContainsFunc(out.agreed[key], func(name string) bool { return strings.HasPrefix(name, agreed.ScreenId+"/") }) {
				out.problem = fmt.Sprintf("State %q of route %s names several agreed states of screen %s. It can show only one agreed state of a screen. Declare a separate state for each. Nothing was saved.", agreed.State, route, agreed.ScreenId)
			}
			out.agreed[key] = append(out.agreed[key], agreed.ScreenId+"/"+agreed.AgreedState)
		}
	}
	if out.problem == "" && len(out.items) > maxUIItems {
		out.problem = fmt.Sprintf("One declaration holds at most %d states, and this one has %d. Declare the components and routes in several calls. Nothing was saved.", maxUIItems, len(out.items))
	}
	return out
}

// inventoryPage returns the items from an offset that fit one reply, and the offset of the next page. The
// states of one component or route stay together. It reports false for an offset inside a page.
func inventoryPage(items []*link.UiItem, offset int) ([]*link.UiItem, int, bool) {
	for start := 0; ; {
		end, size := start, 0
		for end < len(items) {
			next, added := end, 0
			for next < len(items) && items[next].SourcePath == items[end].SourcePath && items[next].Name == items[end].Name && items[next].Route == items[end].Route {
				added += proto.Size(items[next]) + 32
				next++
			}
			if end > start && (next-start > maxUIPage || size+added > uiPageBytes) {
				break
			}
			end, size = next, size+added
		}
		if start == offset {
			next := end
			if end == len(items) {
				next = 0
			}
			return items[start:end], next, true
		}
		if start = end; start > offset || start == len(items) {
			return nil, 0, false
		}
	}
}

// uiTeam returns the agent whose declarations a caller works on. A builder works on those of its team lead.
func uiTeam(ctx context.Context, tx *store.Tx, c caller, role string) (team string, err error) {
	if role != "builder" {
		return c.agent, nil
	}
	err = tx.QueryRow(ctx, "SELECT coalesce(started_by_agent_id,'') FROM agents WHERE id=$1", c.agent).Scan(&team)
	return team, err
}

// The same import and selection checks apply before every drawing tool. A builder passes them while it holds
// a task of a team with an unfinished sprint. Its profile and uiPlan leave it only the capture.
func uiScope(ctx context.Context, tx *store.Tx, c caller, role string) (*web.ImportExtras, error) {
	if c.projectID == "" {
		return nil, nil
	}
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM projects p JOIN import_options o ON o.project_id=p.id
 JOIN project_stages ps ON ps.project_id=p.id
 JOIN agents a ON a.project_id=p.id AND a.id=$2
 WHERE p.id=$1 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
 AND ps.phase_id='import' AND a.state IN ('working','idle')
 AND o.setup_policy IN ('prepare','manual')
 AND (p.lead_agent_id=a.id OR EXISTS (SELECT 1 FROM teams t JOIN agents l ON l.id=t.id AND l.role='team_lead' AND l.started_by_agent_id=p.lead_agent_id
 JOIN sprints sp ON sp.project_id=p.id AND sp.id=ANY(t.sprint_ids) AND sp.phase_id<>'done'
 WHERE t.project_id=p.id AND NOT t.deleted AND (t.id=a.id OR (a.role='builder' AND a.started_by_agent_id=t.id
 AND EXISTS (SELECT 1 FROM tasks k WHERE k.sprint_id=sp.id AND k.holder_agent_id=a.id AND k.state='claimed'))))))`, c.projectID, c.agent).Scan(&allowed)
	if err != nil || !allowed {
		return nil, err
	}
	return projects.ImportExtras(ctx, tx, c.projectID)
}

func (s *Service) recordUIInventory(ctx context.Context, tx *store.Tx, work designWork, req *link.RecordUiInventoryRequest) (*link.CallToolResponse, error) {
	c, role := work.c, work.role
	if role == "builder" {
		return toolRefusal(errInvalid)
	}
	extras, err := uiScope(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	if req.NothingToDraw != "" {
		if extras == nil || len(req.Components)+len(req.Screens) > 0 || req.Offset > 0 {
			return toolRefusal(errInvalid)
		}
		refusal, err := board.DeclareEmptyCell(ctx, tx, c.projectID, declaringTeam(c, role), extras, req.Cell, req.NothingToDraw)
		if err != nil {
			return nil, err
		}
		if refusal != "" {
			return previewUnavailable(refusal), nil
		}
		return &link.CallToolResponse{Result: &link.CallToolResponse_RecordUiInventory{RecordUiInventory: &link.RecordUiInventoryResult{}}}, nil
	}
	declared := uiInventory(extras, req)
	if declared.problem != "" {
		return previewUnavailable(declared.problem), nil
	}
	items := declared.items
	if len(items)+len(declared.gone) == 0 {
		// A skipped or deferred source already has an owner. Only a missing
		// mapping warrants asking the lead for a different source path.
		if extras != nil {
			for _, component := range req.Components {
				if uiSourceCell(extras, component.GetSourcePath()) == nil {
					return previewUnavailable("An interface component is unmapped. Its source_path must identify the defining file in a Now interface cell."), nil
				}
			}
			for _, screen := range req.Screens {
				if uiSourceCell(extras, screen.GetSourcePath()) == nil {
					return previewUnavailable("A screen is unmapped. Its source_path must identify the defining file in a Now interface cell."), nil
				}
			}
		}
		return toolRefusal(errInvalid)
	}
	page, next, ok := inventoryPage(items, int(req.Offset))
	if !ok {
		return toolRefusal(errInvalid)
	}
	result := &link.RecordUiInventoryResult{Items: page, NextOffset: uint32(next), Total: uint32(len(items))}
	reply := &link.CallToolResponse{Result: &link.CallToolResponse_RecordUiInventory{RecordUiInventory: result}}
	if req.Offset > 0 {
		for _, item := range page {
			err := tx.QueryRow(ctx, `SELECT node_id FROM ui_items WHERE repository_id=$1 AND item_key=$2 AND inventory_project=$3 AND source_path=$4 AND source_commit<>''`,
				c.repositoryID, item.Key, c.projectID, item.SourcePath).Scan(&item.NodeId)
			if errors.Is(err, pgx.ErrNoRows) {
				return previewUnavailable("This declaration is not the saved one. Send it without an offset first."), nil
			}
			if err != nil {
				return nil, err
			}
		}
		return reply, nil
	}
	for _, screen := range req.Screens {
		conflict, err := board.AgreedPathConflict(ctx, tx, c.projectID, extras, req.Cell, screen.ScreenIds)
		if err != nil {
			return nil, err
		}
		if conflict != "" {
			return previewUnavailable(conflict), nil
		}
	}
	var commit string
	if err := tx.QueryRow(ctx, "SELECT "+importscope.SourceCommit+" FROM projects p WHERE p.id=$1", c.projectID).Scan(&commit); err != nil {
		return nil, err
	}
	if commit == "" {
		return toolRefusal(errInvalid)
	}
	for _, item := range declared.gone {
		stored, err := storedUISources(ctx, tx, c.repositoryID, c.projectID, req.Cell, item)
		if err != nil {
			return nil, err
		}
		if len(stored) == 0 {
			return previewUnavailable(item.Name + item.Route + " is not recorded for this import. Omit it, or list its states."), nil
		}
		// A file that never existed proves nothing about the recorded one.
		if !slices.Contains(stored, item.SourcePath) {
			return previewUnavailable(item.Name + item.Route + " is recorded at " + strings.Join(stored, " and ") + ". Name that file to record that it left its source. Nothing was saved."), nil
		}
	}
	sources := map[string][]*link.UiItem{}
	for _, item := range slices.Concat(items, declared.gone) {
		sources[item.SourcePath] = append(sources[item.SourcePath], item)
	}
	// Removed declarations have no item key. Match each by its original source and name or route.
	type sourceRef struct{ file, name, route string }
	ref := func(item *link.UiItem) sourceRef { return sourceRef{item.SourcePath, item.Name, item.Route} }
	matches, err := outsideDesign(ctx, s, work, "inventory", commit, func(ctx context.Context) (map[sourceRef]bool, error) {
		found := map[sourceRef]bool{}
		var refs []*link.UiItem
		for _, item := range slices.Concat(items, declared.gone) {
			id := ref(item)
			if _, seen := found[id]; seen {
				continue
			}
			found[id] = false
			refs = append(refs, item)
		}
		for len(refs) > 0 {
			batch := &link.ResolveObjects{Commit: commit}
			// Leave headroom for the call envelope on the runner link.
			for len(refs) > 0 && len(batch.Paths) < 256 && proto.Size(batch) < 192<<10 {
				item := refs[0]
				refs = refs[1:]
				batch.Paths = append(batch.Paths, item.SourcePath)
				batch.Declarations = append(batch.Declarations, item)
			}
			res, e := s.call(ctx, c.place, machinecalls.Request{Call: &link.MachineCall{Kind: &link.MachineCall_ResolveObjects{ResolveObjects: batch}}})
			if e != nil {
				return nil, errDesignUnread
			}
			got := res.Reply.GetResolveObjects()
			if len(got.GetObjects()) != len(batch.Paths) || len(got.GetMatches()) != len(batch.Paths) {
				return nil, errDesignUnread
			}
			for i, item := range batch.Declarations {
				if got.Objects[i] == "" && (item.State != "" || got.Matches[i]) {
					return nil, errDesignUnread
				}
				found[ref(item)] = got.Matches[i]
			}
		}
		return found, nil
	}, "")
	if errors.Is(err, errDesignUnread) {
		return previewUnavailable("Studio could not read the declared interface source at the import's source commit. Check the source path and machine connection."), nil
	}
	if err != nil {
		return toolRefusal(err)
	}
	if matches == nil {
		return &link.CallToolResponse{}, nil
	}
	for _, refs := range sources {
		for _, item := range refs {
			switch found := (*matches)[ref(item)]; {
			case item.State != "" && !found:
				return previewUnavailable("The declared component or route was not found in its source at the import's source commit. Name the defining file."), nil
			case item.State == "" && found:
				if item.Route == "" {
					return previewUnavailable(item.Name + " is still in its source at the import's source commit, so list its states."), nil
				}
				reason, err := declared.routeRemovalGap(ctx, tx, c, req.Cell, item)
				if err != nil {
					return nil, err
				}
				if reason != "" {
					return previewUnavailable(reason), nil
				}
			}
		}
	}
	if err := saveUIItems(ctx, tx, c.repositoryID, c.projectID, req.Cell, declaringTeam(c, role), commit, items, declared.gone); err != nil {
		if conflict, ok := err.(uiOwnershipConflict); ok {
			return previewUnavailable(conflict.Error()), nil
		}
		return nil, err
	}
	if len(items) > 0 {
		if err := board.RemoveEmptyCell(ctx, tx, c.projectID, req.Cell); err != nil {
			return nil, err
		}
	}
	for route, screens := range declared.screens {
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET screen_ids=$5 WHERE repository_id=$1 AND inventory_project=$2 AND cell=$3 AND route=$4",
			c.repositoryID, c.projectID, req.Cell, route, screens); err != nil {
			return nil, err
		}
	}
	for _, item := range items {
		if item.Route == "" {
			continue
		}
		agreed := ""
		if names := declared.agreed[item.Key]; len(names) > 0 {
			data, err := json.Marshal(names)
			if err != nil {
				return nil, err
			}
			agreed = string(data)
		}
		if _, err := tx.Exec(ctx, "UPDATE ui_items SET agreed_states=$3 WHERE repository_id=$1 AND item_key=$2", c.repositoryID, item.Key, agreed); err != nil {
			return nil, err
		}
	}
	return reply, nil
}

// A route must retain the state name and the agreed name it shows for each screen.
// A state without a screen identifier has no provable replacement.
type uiRouteState struct {
	state   string
	screens map[string]string
}

func routeState(state, screens string, agreed []string) uiRouteState {
	s := uiRouteState{state, map[string]string{}}
	for id := range strings.SplitSeq(screens, ",") {
		if id != "" {
			s.screens[id] = state
		}
	}
	for _, mapping := range agreed {
		id, name, ok := strings.Cut(mapping, "/")
		if ok && s.screens[id] != "" {
			s.screens[id] = name
		}
	}
	return s
}

func (s uiRouteState) missingFrom(other uiRouteState) string {
	if other.state != s.state {
		return fmt.Sprintf("state %q", s.state)
	}
	// A state name such as "ready" says nothing about the page that shows it.
	if len(s.screens) == 0 {
		return "the same agreed screen, which this entry does not name,"
	}
	for id, name := range s.screens {
		if other.screens[id] == "" {
			return "screen " + id
		}
		if other.screens[id] != name {
			return fmt.Sprintf("agreed state %q of screen %s under state %q", name, id, s.state)
		}
	}
	return ""
}

func (d uiDeclaration) routeRemovalGap(ctx context.Context, tx *store.Tx, c caller, cell string, item *link.UiItem) (string, error) {
	// Lock both sides so concurrent removals cannot each rely on the other.
	// Retired states count as drawing history, never as replacement routes.
	rows, err := tx.Query(ctx, `SELECT route,state,screen_ids,agreed_states,node_id,inventory_project
 FROM ui_items WHERE repository_id=$1 AND cell=$2 AND route<>''
 AND (inventory_project=$3 AND (route=$4 OR source_path=$5)
 OR inventory_project='' AND retired_project=$3 AND route=$4)
 ORDER BY route,state FOR UPDATE`, c.repositoryID, cell, c.projectID, item.Route, item.SourcePath)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var required []uiRouteState
	others := map[string]map[string]uiRouteState{}
	for rows.Next() {
		var route, state, screens, mapped, node, project string
		if err := rows.Scan(&route, &state, &screens, &mapped, &node, &project); err != nil {
			return "", err
		}
		if route == item.Route && node != "" {
			return fmt.Sprintf("%s is still in its source and state %q was already drawn, so list its states.", route, state), nil
		}
		if project == "" {
			continue
		}
		var agreed []string
		if mapped != "" {
			if err := json.Unmarshal([]byte(mapped), &agreed); err != nil {
				return "", err
			}
		}
		s := routeState(state, screens, agreed)
		if route == item.Route {
			required = append(required, s)
			continue
		}
		if others[route] == nil {
			others[route] = map[string]uiRouteState{}
		}
		others[route][s.state] = s
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// One recorded route must cover every state both before and after this batch.
	next := map[string]map[string]uiRouteState{}
	for _, it := range d.items {
		if it.SourcePath == item.SourcePath && others[it.Route] != nil {
			if next[it.Route] == nil {
				next[it.Route] = map[string]uiRouteState{}
			}
			next[it.Route][it.State] = routeState(it.State, d.screens[it.Route], d.agreed[it.Key])
		}
	}
	for _, want := range required {
		missing := fmt.Sprintf("state %q", want.state)
		for route, states := range others {
			gap := want.missingFrom(states[want.state])
			if _, changed := d.screens[route]; changed && gap == "" {
				gap = want.missingFrom(next[route][want.state])
			}
			if gap != "" {
				delete(others, route)
				missing = gap
			}
		}
		if len(others) == 0 {
			return fmt.Sprintf("%s is still in its source, so keep another recorded route in %s that also shows %s before removing it.", item.Route, item.SourcePath, missing), nil
		}
	}
	return "", nil
}

// declaringTeam is the team that owns a declaration. It is empty for the Import lead.
func declaringTeam(c caller, role string) string {
	if role == "team_lead" {
		return c.agent
	}
	return ""
}

// storedUISources returns the files at which the import recorded a component or route. A declaration
// that was already saved leaves only retired rows, and it can be repeated.
func storedUISources(ctx context.Context, tx *store.Tx, repo, project, cell string, item *link.UiItem) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT source_path,inventory_project FROM ui_items WHERE repository_id=$1 AND cell=$2 AND component_name=$3 AND route=$4
 AND (inventory_project=$5 OR inventory_project='' AND retired_project=$5) ORDER BY source_path`, repo, cell, item.Name, item.Route, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var active, retired []string
	for rows.Next() {
		var file, owner string
		if err := rows.Scan(&file, &owner); err != nil {
			return nil, err
		}
		if owner == "" {
			retired = append(retired, file)
		} else {
			active = append(active, file)
		}
	}
	if len(active) == 0 || item.Route == "" && slices.Contains(retired, item.SourcePath) {
		active = append(active, retired...)
	}
	return slices.Compact(slices.Sorted(slices.Values(active))), rows.Err()
}

type uiOwnershipConflict struct{ item, owner string }

func (e uiOwnershipConflict) Error() string {
	owner := "the Import lead"
	if e.owner != "" {
		owner = "team " + e.owner
	}
	return e.item + " is already assigned to " + owner + ". Omit it from this batch. For a shared component, ask the assigned lead for its checked master key."
}

func saveUIItems(ctx context.Context, tx *store.Tx, repo, project, cell, team, commit string, items, gone []*link.UiItem) error {
	// A declaration lists all states of one symbol or route. Retire missing
	// states from this import without deleting their repository drawings.
	type identity struct{ source, name, route string }
	// Moving a router file does not change the identity of its routes.
	identityOf := func(source, name, route string) identity {
		if route != "" {
			source = ""
		}
		return identity{source, name, route}
	}
	declared := map[identity]map[string]bool{}
	for _, item := range items {
		id := identityOf(item.SourcePath, item.Name, item.Route)
		if declared[id] == nil {
			declared[id] = map[string]bool{}
		}
		declared[id][item.Key] = true
	}
	for _, item := range gone {
		declared[identityOf(item.SourcePath, item.Name, item.Route)] = map[string]bool{}
	}
	// A refresh releases the items whose sources changed, and a team without a sprint or one that the
	// owner deleted leaves its items. Another team can take both over.
	rows, err := tx.Query(ctx, `SELECT item_key,source_path,component_name,route,inventory_team,source_commit,verified_through,
 source_commit='' OR inventory_team<>'' AND NOT EXISTS(SELECT 1 FROM teams t WHERE t.id=ui_items.inventory_team AND NOT t.deleted AND cardinality(t.sprint_ids)>0) FROM ui_items
 WHERE repository_id=$1 AND inventory_project=$2 AND cell=$3`, repo, project, cell)
	if err != nil {
		return err
	}
	// Only a refresh releases an active item's evidence. Repeating a whole
	// declaration must preserve the original capture commit for its other states.
	type provenance struct{ path, commit string }
	retained := map[string]provenance{}
	var retired []string
	for rows.Next() {
		var id identity
		var key, owner, sourceCommit, through string
		var free bool
		if err = rows.Scan(&key, &id.source, &id.name, &id.route, &owner, &sourceCommit, &through, &free); err != nil {
			rows.Close()
			return err
		}
		if sourceCommit != "" && through == commit {
			retained[key] = provenance{id.source, sourceCommit}
		}
		id = identityOf(id.source, id.name, id.route)
		if declared[id] != nil && team != "" && owner != team && !free {
			rows.Close()
			item := id.name
			if id.route != "" {
				item = id.route
			}
			return uiOwnershipConflict{item, owner}
		}
		if states := declared[id]; states != nil && !states[key] {
			retired = append(retired, key)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, key := range retired {
		if _, err = tx.Exec(ctx, `UPDATE ui_items SET retired_project=inventory_project,inventory_project='',verified_through='',checked=false,prior_capture=NULL,prior_checked=false,prior_digest=NULL,prior_source_commit='' WHERE repository_id=$1 AND item_key=$2 AND inventory_project=$3`, repo, key, project); err != nil {
			return err
		}
		// A retired state may be a master or the target of a click. Only those screens lose their checks.
		if err = invalidateDependents(ctx, tx, repo, key); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE ui_items SET checked=false WHERE repository_id=$1
 AND item_key IN (SELECT screen_key FROM ui_flows WHERE repository_id=$1 AND destination_key=$2)`, repo, key); err != nil {
			return err
		}
	}
	for _, item := range items {
		sourceCommit := commit
		if previous, ok := retained[item.Key]; ok && previous.path == item.SourcePath {
			sourceCommit = previous.commit
		}
		err := tx.QueryRow(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,component_name,route,state,inventory_project,inventory_team,source_commit)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT (repository_id,item_key) DO UPDATE SET source_path=excluded.source_path,cell=excluded.cell,inventory_project=excluded.inventory_project,retired_project='',inventory_team=excluded.inventory_team,source_commit=excluded.source_commit,
 verified_through=CASE WHEN ui_items.inventory_project=excluded.inventory_project AND ui_items.source_path=excluded.source_path AND ui_items.source_commit=excluded.source_commit THEN ui_items.verified_through ELSE '' END,
 prior_capture=CASE WHEN ui_items.inventory_project=excluded.inventory_project AND ui_items.source_path=excluded.source_path THEN ui_items.prior_capture END,
 prior_digest=CASE WHEN ui_items.inventory_project=excluded.inventory_project AND ui_items.source_path=excluded.source_path THEN ui_items.prior_digest END,
 prior_source_commit=CASE WHEN ui_items.inventory_project=excluded.inventory_project AND ui_items.source_path=excluded.source_path THEN ui_items.prior_source_commit ELSE '' END,
 prior_checked=ui_items.prior_checked AND ui_items.inventory_project=excluded.inventory_project AND ui_items.source_path=excluded.source_path,
 observations=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.observations END,
 catalog=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.catalog END,
 definition_keys=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.definition_keys END,
 capture_script=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.capture_script END,
 blocked_composition=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.blocked_composition END,
 composition=CASE WHEN ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell THEN ui_items.composition END,
 node_id=CASE WHEN ui_items.inventory_project=excluded.inventory_project THEN ui_items.node_id ELSE '' END,
 design_path=CASE WHEN ui_items.inventory_project=excluded.inventory_project THEN ui_items.design_path ELSE '' END,
 snapshot=CASE WHEN ui_items.inventory_project=excluded.inventory_project THEN ui_items.snapshot ELSE '' END,
 pending_save=CASE WHEN ui_items.inventory_project=excluded.inventory_project THEN ui_items.pending_save END,
 checked_digest=CASE WHEN ui_items.inventory_project=excluded.inventory_project THEN ui_items.checked_digest END,
 placement_ok=ui_items.placement_ok AND ui_items.inventory_project=excluded.inventory_project,
 interaction_ok=ui_items.interaction_ok AND ui_items.inventory_project=excluded.inventory_project,
 visual_ok=ui_items.visual_ok AND ui_items.inventory_project=excluded.inventory_project,
 capture=CASE WHEN ui_items.inventory_project=excluded.inventory_project AND ui_items.source_commit=excluded.source_commit THEN ui_items.capture END,
 checked=ui_items.checked AND ui_items.source_commit=excluded.source_commit AND ui_items.source_path=excluded.source_path AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell
 RETURNING node_id`, repo, item.Key, cell, item.SourcePath, item.Name, item.Route, item.State, project, team, sourceCommit).Scan(&item.NodeId)
		if err != nil {
			return err
		}
	}
	return nil
}
