package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Supply the inventory and agreed screen facts for this exact job. The
// runner creates labels and section keys at the editor boundary.
func (j *uiJob) drawingFacts(ctx context.Context, q querier, t target, item *uiInventoryItem) error {
	j.Label = &pb.ImportLabel{Cell: item.cell, SourcePath: item.SourcePath, Symbol: item.Name, Route: item.Route, State: item.State}
	if item.Route == "" {
		j.Kind = "component"
		return nil
	}
	j.Kind = "screen"
	id, state := item.agreedScreen()
	if id == "" {
		return nil
	}
	j.Label.ScreenId, j.Label.State = id, state
	mocks, err := selectMock(ctx, q, t.key(), "", 0)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	for _, screen := range mocks.record.GetScreens() {
		if screen.Id == id {
			j.Label.Title = screen.Name
			break
		}
	}
	return nil
}

// A route can show more than one agreed screen. Use an explicit state
// mapping to disambiguate, otherwise leave the section with the route.
func (item *uiInventoryItem) agreedScreen() (string, string) {
	var aliases []string
	if item.agreedStates != "" && json.Unmarshal([]byte(item.agreedStates), &aliases) != nil {
		return "", ""
	}
	screens := routeState(item.State, item.screenIDs, aliases).screens
	if len(screens) == 1 {
		for id, state := range screens {
			return id, state
		}
	}
	if len(aliases) == 1 {
		id, _, _ := strings.Cut(aliases[0], "/")
		if state := screens[id]; state != "" {
			return id, state
		}
	}
	return "", ""
}
