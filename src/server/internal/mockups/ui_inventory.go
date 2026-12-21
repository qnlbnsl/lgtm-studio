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
 AND EXISTS (SELECT 1 FROM teams t WHERE t.id=a.id AND t.project_id=p.id AND NOT t.deleted AND cardinality(t.sprint_ids)>0))))`, c.projectID, c.agent).Scan(&allowed)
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
	if err := saveUIItems(ctx, tx, c.repositoryID, req.Cell, items); err != nil {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_RecordUiInventory{RecordUiInventory: &link.RecordUiInventoryResult{Items: items}}}, nil
}

func saveUIItems(ctx context.Context, tx *store.Tx, repo, cell string, items []*link.UiItem) error {
	for _, item := range items {
		// A new inventory must not reset a drawing or a prior review.
		err := tx.QueryRow(ctx, `INSERT INTO ui_items(repository_id,item_key,cell,source_path,component_name,route,state)
 VALUES ($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (repository_id,item_key) DO UPDATE SET cell=excluded.cell
 RETURNING node_id`, repo, item.Key, cell, item.SourcePath, item.Name, item.Route, item.State).Scan(&item.NodeId)
		if err != nil {
			return err
		}
	}
	return nil
}
