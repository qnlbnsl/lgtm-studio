package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) planStates(ctx context.Context, j *uiJob, inv *pb.ImportInventory) (*pb.ImportPlan, error) {
	if proto.Size(inv) > importlimits.InventoryBytes {
		return nil, errors.New("The observation batch is too large. Split the requested states into smaller lists.")
	}
	var out pb.ImportPlan
	if err := s.runAssignment(ctx, nil, j, inv, false, false, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// The queue retains stable per-state receipts. The runner orders the work
// and supplies missing navigation, but cannot add states to the request.
func (l *uiList) installPlan(plan *pb.ImportPlan) error {
	n := len(l.input.States)
	byKey := make(map[string]int, n)
	for i, v := range l.input.States {
		byKey[v.Key] = i
	}
	states := make([]agentactions.UIState, 0, n)
	order := make([]int, 0, n)
	scripts := map[string]*pb.UiPageScript{}
	deps := map[string][]string{}
	for _, t := range plan.Tasks {
		i, ok := byKey[t.GetKey()]
		if !ok {
			continue
		}
		delete(byKey, t.Key)
		v := l.input.States[i]
		if proto.Size(v.Script) == 0 && t.Script != nil {
			v.Script = t.Script
			scripts[v.Key] = t.Script
		}
		if len(t.Requires) > 0 {
			deps[t.Key] = t.Requires
		}
		if len(l.progress.Order) > 0 {
			i = l.progress.Order[i]
		}
		order = append(order, i)
		states = append(states, v)
	}
	if len(states) != n {
		return errMachineReply
	}
	l.input.States = states
	l.progress.Order = order
	l.progress.Scripts = scripts
	l.progress.Requires = deps
	l.progress.Planned = true
	return nil
}

// A separate turn commits the plan before any drawing can be changed.
func (s *Service) automaticList(ctx context.Context, l *uiList) (bool, error) {
	if l.tool != "capture_ui_page" || l.progress.Planned || l.done() != 0 || l.staged != 0 ||
		!slices.ContainsFunc(l.input.States, func(v agentactions.UIState) bool { return proto.Size(v.Script) == 0 }) {
		return false, nil
	}
	inv := &pb.ImportInventory{Chunk: true}
	requested := map[string]*pb.UiPageScript{}
	for _, v := range l.input.States {
		requested[v.Key] = v.Script
	}
	owner := &uiJob{project: l.project}
	err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, machine, err := l.current(ctx, tx); err != nil {
			return err
		} else if machine == "" {
			return errListStopped
		}
		c, err := toolCaller(ctx, tx, l.machine, l.agent)
		if err != nil {
			return err
		}
		extras, err := uiScope(ctx, tx, c, l.role)
		if err != nil {
			return err
		}
		if ok, err := projects.ImportWorkApproved(ctx, tx, l.project, false); err != nil {
			return err
		} else if !ok {
			return errUIUnapproved
		}
		if err := tx.QueryRow(ctx, `SELECT a.machine_id,a.worktree_path,a.id FROM projects p JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id WHERE p.id=$1`, l.project).Scan(&owner.owner.machine, &owner.owner.checkout, &owner.owner.agent); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT item_key,cell,source_path,component_name,route,state,inventory_team,capture_script,observations FROM ui_items WHERE repository_id=$1 AND inventory_project=$2 AND source_commit<>'' AND (route='' OR item_key=ANY($3)) ORDER BY item_key`, c.repositoryID, l.project, slices.Collect(maps.Keys(requested)))
		if err != nil {
			return err
		}
		defer rows.Close()
		size := 0
		for rows.Next() {
			d := &pb.UiItem{}
			var cell, team string
			var raw, obs []byte
			if err := rows.Scan(&d.Key, &cell, &d.SourcePath, &d.Name, &d.Route, &d.State, &team, &raw, &obs); err != nil {
				return err
			}
			if !selectedUI(extras, cell, d.SourcePath) {
				continue
			}
			script, asked := requested[d.Key]
			if asked && l.role != "lead" && team != l.team {
				return errUIScope
			}
			item := &pb.ImportItem{Key: d.Key, Component: d.Route == "", Declaration: d}
			if proto.Size(script) > 0 {
				item.Script = script
			} else if asked && len(raw) > 0 && json.Unmarshal(raw, &item.Script) != nil {
				return errMachineReply
			}
			if len(obs) > 0 && json.Unmarshal(obs, &item.Observations) != nil {
				return errMachineReply
			}
			size += proto.Size(item) + 6
			if size > importlimits.InventoryBytes {
				return errInvalid
			}
			inv.Items = append(inv.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return true, err
	}
	plan, err := s.planStates(ctx, owner, inv)
	if err != nil {
		return true, err
	}
	// When a new master has no navigation of its own, its first screen
	// can supply the guard. Authorize every preview before observing it.
	byKey := map[string]*pb.ImportItem{}
	for _, item := range inv.Items {
		byKey[item.Key] = item
	}
	missing := func() bool {
		for _, task := range plan.Tasks {
			if _, ok := requested[task.Key]; ok && task.Script == nil && byKey[task.Key].GetComponent() {
				return true
			}
		}
		return false
	}
	for i, v := range l.input.States {
		if !missing() {
			break
		}
		item := byKey[v.Key]
		if item == nil {
			return true, errUIScope
		}
		if item.Component || len(item.Observations) > 0 {
			continue
		}
		for _, t := range plan.Tasks {
			if t.Key == v.Key && t.Script != nil {
				item.Script = t.Script
			}
		}
		if item.Script == nil {
			continue
		}
		l.input.States[i].Script = item.Script
		var part uiPart
		reply, e := s.listOperation(ctx, l, i, false, &part)
		if e != nil {
			return true, e
		}
		if reply != nil || part.plan == nil {
			l.input.States[i].Script = v.Script
			continue
		}
		script := proto.CloneOf(item.Script)
		script.Observe = true
		var capture uiCapture
		if e := s.uiExchange(ctx, part.plan.machine, &pb.HttpExchange{PreviewId: l.input.Preview, Capture: script}, nil, &capture); e != nil {
			return true, e
		}
		if capture.Landed != part.plan.Capture.Landed || json.Unmarshal(capture.Observations, &item.Observations) != nil {
			return true, errMachineReply
		}
		l.input.States[i].Script = v.Script
		plan, err = s.planStates(ctx, owner, inv)
		if err != nil {
			return true, err
		}
	}
	return true, l.installPlan(plan)
}
