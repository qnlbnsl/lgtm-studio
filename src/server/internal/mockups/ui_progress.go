package mockups

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Queued lists survive a restart. The drawing lock, single calls and flow
// batches live only in this process. Read them under the queue's mutex and
// never hold that mutex across a database read.
type drawingCall struct {
	project, list, team, agent, tool, key string
	running                               bool
	at                                    time.Time
}

type drawingContext struct{}

func (s *Service) beginDrawing(call *drawingCall) {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	s.drawing = append(s.drawing, call)
}

func (s *Service) endDrawing(call *drawingCall, finished bool) {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	s.drawing = slices.DeleteFunc(s.drawing, func(x *drawingCall) bool { return x == call })
	if !finished || call.list != "" {
		return
	}
	// Retain at most one last single call per recent import.
	s.lastDrawing = slices.DeleteFunc(s.lastDrawing, func(x drawingCall) bool { return x.project == call.project })
	call.at = time.Now()
	s.lastDrawing = append(s.lastDrawing, *call)
	if len(s.lastDrawing) > 128 {
		s.lastDrawing = s.lastDrawing[1:]
	}
}

func (d drawingCall) row(state string) *web.ImportDrawingWork {
	return &web.ImportDrawingWork{TeamId: d.team, AgentId: d.agent, Tool: d.tool, Key: d.key, Total: 1, State: state}
}

func (s *Service) DrawingProgress(ctx context.Context, tx *store.ReadTx, project string) ([]*web.ImportDrawingWork, error) {
	var work []*web.ImportDrawingWork
	var last *web.ImportDrawingWork
	var finished time.Time
	active := map[string]bool{}
	s.uiMu.Lock()
	for _, c := range s.drawing {
		if c.project != project {
			continue
		}
		if c.list != "" {
			active[c.list] = c.running
			continue
		}
		row := c.row("queued")
		if c.running {
			row.State = "running"
		}
		work = append(work, row)
	}
	for _, c := range s.lastDrawing {
		if c.project == project {
			last = c.row("finished")
			last.Done = 1
			finished = c.at
		}
	}
	s.uiMu.Unlock()
	rows, err := tx.Query(ctx, `SELECT id,team_id,agent_id,tool,status,request,progress,ready_at FROM ui_lists l
 WHERE project_id=$1 AND (status='queued' OR id=(SELECT id FROM ui_lists WHERE project_id=$1 AND status='finished' ORDER BY last_turn DESC,id DESC LIMIT 1))
 ORDER BY (ready_at<=clock_timestamp()) DESC,(staged>0) DESC,(SELECT max(t.last_turn) FROM ui_lists t WHERE t.team_id=l.team_id),last_turn,ready_at,id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		row := new(web.ImportDrawingWork)
		var id string
		var input, progress []byte
		var at time.Time
		if err := rows.Scan(&id, &row.TeamId, &row.AgentId, &row.Tool, &row.State, &input, &progress, &at); err != nil {
			return nil, err
		}
		// Skip scripts, checks and evidence. Only keys and counts leave the server.
		var request struct{ States []struct{ Key string } }
		var result struct {
			Passed, Failed []json.RawMessage
			Order          []int
		}
		if err := json.Unmarshal(input, &request); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(progress, &result); err != nil {
			return nil, err
		}
		row.Total = uint32(len(request.States))
		row.Done = uint32(len(result.Passed) + len(result.Failed))
		if row.Total > 0 {
			i := int(min(row.Done, row.Total-1))
			if len(result.Order) == len(request.States) {
				i = result.Order[i]
			}
			row.Key = request.States[i].Key
		}
		if row.State == "finished" {
			if at.After(finished) {
				last = row
			}
			continue
		}
		if active[id] {
			row.State = "running"
		}
		work = append(work, row)
	}
	if last != nil {
		work = append(work, last)
	}
	return work, rows.Err()
}
