package mockups

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// Resolve ownership before looking at selection. A deferred nested cell
// cannot be imported through a selected parent.
func uiOwner(extras *web.ImportExtras, source string) string {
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
	if !match.GetSelected() {
		return ""
	}
	return match.Component
}

func uiInventory(extras *web.ImportExtras, req *link.RecordUiInventoryRequest) []*link.UiItem {
	selected := false
	for _, cell := range extras.GetCells() {
		if cell.Part == web.ImportPart_IMPORT_PART_INTERFACE && cell.Selected && cell.Component == req.Cell {
			selected = true
		}
	}
	if !selected || req.Cell == "" {
		return nil
	}
	var items []*link.UiItem
	seen := map[string]bool{}
	valid := func(s string) bool {
		return len(s) > 0 && len(s) <= 160 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
	}
	add := func(source, name, route string, states []string) bool {
		if len(states) == 0 {
			return false
		}
		// File and symbol identify a component across scans. Two independent
		// products may both serve "/" so screen routes are relative to a cell.
		identity := source + "\x00" + name
		if route != "" {
			identity = "\x00" + req.Cell + "\x00" + route
		}
		for _, state := range states {
			if !valid(state) || len(items) >= 128 {
				return false
			}
			digest := sha256.Sum256([]byte(identity + "\x00" + state))
			key := hex.EncodeToString(digest[:])
			if seen[key] {
				return false
			}
			seen[key] = true
			items = append(items, &link.UiItem{Key: key, SourcePath: source, Name: name, Route: route, State: state})
		}
		return true
	}
	for _, c := range req.Components {
		if !validPath(c.GetSourcePath()) || uiOwner(extras, c.SourcePath) != req.Cell || !valid(c.Name) || !add(c.SourcePath, c.Name, "", c.States) {
			return nil
		}
	}
	for _, s := range req.Screens {
		route := s.GetRoute()
		if route == "" {
			return nil
		}
		if _, err := liveRoute(&link.ReadDesignRecordRequest{PreviewId: proto.String("inventory"), Route: &route}); err != nil || !add("", "", route, s.States) {
			return nil
		}
	}
	if proto.Size(&link.RecordUiInventoryResult{Items: items}) > 32<<10 {
		return nil
	}
	return items
}

// The same import and selection checks apply before every drawing tool.
func uiScope(ctx context.Context, tx *store.Tx, c caller, role string) (*web.ImportExtras, error) {
	if c.projectID == "" || (role != "lead" && role != "team_lead") {
		return nil, nil
	}
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM projects p JOIN import_options o ON o.project_id=p.id
 JOIN project_stages ps ON ps.project_id=p.id
 JOIN agents a ON a.project_id=p.id AND a.id=$2
 WHERE p.id=$1 AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
 AND NOT o.promoted AND ps.phase_id='import' AND a.state='working'
 AND o.setup_policy IN ('prepare','manual')
 AND (p.lead_agent_id=a.id OR (a.role='team_lead' AND a.started_by_agent_id=p.lead_agent_id
 AND EXISTS (SELECT 1 FROM teams t WHERE t.id=a.id AND t.project_id=p.id AND NOT t.deleted AND EXISTS (SELECT 1 FROM sprints sp WHERE sp.project_id=p.id AND sp.id=ANY(t.sprint_ids) AND sp.phase_id<>'done')))))`, c.projectID, c.agent).Scan(&allowed)
	if err != nil || !allowed {
		return nil, err
	}
	return projects.ImportExtras(ctx, tx, c.projectID)
}

func recordUIInventory(ctx context.Context, tx *store.Tx, c caller, role string, req *link.RecordUiInventoryRequest) (*link.CallToolResponse, error) {
	extras, err := uiScope(ctx, tx, c, role)
	if err != nil {
		return nil, err
	}
	items := uiInventory(extras, req)
	if len(items) == 0 {
		return toolRefusal(errInvalid)
	}
	if err := saveUIItems(ctx, tx, c.repositoryID, c.projectID, req.Cell, items); err != nil {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_RecordUiInventory{RecordUiInventory: &link.RecordUiInventoryResult{Items: items}}}, nil
}

func saveUIItems(ctx context.Context, tx *store.Tx, repo, project, cell string, items []*link.UiItem) error {
	// A declaration lists all states of one symbol or route. Retire missing
	// states from this import without deleting their repository drawings.
	type identity struct{ source, name, route string }
	declared := map[identity]map[string]bool{}
	for _, item := range items {
		id := identity{item.SourcePath, item.Name, item.Route}
		if declared[id] == nil {
			declared[id] = map[string]bool{}
		}
		declared[id][item.Key] = true
	}
	rows, err := tx.Query(ctx, `SELECT item_key,source_path,component_name,route FROM ui_items
 WHERE repository_id=$1 AND inventory_project=$2 AND cell=$3`, repo, project, cell)
	if err != nil {
		return err
	}
	var retired []string
	for rows.Next() {
		var id identity
		var key string
		if err = rows.Scan(&key, &id.source, &id.name, &id.route); err != nil {
			rows.Close()
			return err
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
		if _, err = tx.Exec(ctx, `UPDATE ui_items SET inventory_project='',checked=false WHERE repository_id=$1 AND item_key=$2 AND inventory_project=$3`, repo, key, project); err != nil {
			return err
		}
	}
	if len(retired) > 0 {
		// A retired state may be a master or the target of a click.
		if _, err = tx.Exec(ctx, `UPDATE ui_items SET checked=false WHERE repository_id=$1 AND inventory_project=$2 AND route<>''`, repo, project); err != nil {
			return err
		}
	}
	for _, item := range items {
		err := tx.QueryRow(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,component_name,route,state,inventory_project)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (repository_id,item_key) DO UPDATE SET cell=excluded.cell,inventory_project=excluded.inventory_project,
 checked=ui_items.checked AND ui_items.inventory_project=excluded.inventory_project AND ui_items.cell=excluded.cell
 RETURNING node_id`, repo, item.Key, cell, item.SourcePath, item.Name, item.Route, item.State, project).Scan(&item.NodeId)
		if err != nil {
			return err
		}
	}
	return nil
}
