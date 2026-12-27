package board

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// assignedInterface is a sprint with the screens and the standalone components that its inventory assigns to it.
type assignedInterface struct {
	sprint     string
	screens    map[string]bool
	components []string
}

// builtInterface tells which states of the selected interface exist before their checks pass. A capture
// proves the page that it shows. Before the capture, only the mockup record names a built page or demo.
// A screen with neither stays unknown. A task names no screen, so nothing here guesses one from a title.
//
// Every assignment is named with its interface paths and its tasks, whatever is recorded already. The
// website counts these tasks for the screens without a record, and an assignment that left the list after
// its last page would move that count backwards.
func builtInterface(ctx context.Context, q querier, project string, extras *web.ImportExtras, assigned []assignedInterface, out *web.GetImportProgressResponse) error {
	if len(out.Parts) == 0 {
		return nil
	}
	pages, demos, sources, err := builtPages(ctx, q, project)
	if err != nil {
		return err
	}
	type item struct {
		Key, Source, Name, Screens string
		Captured                   bool
	}
	rows, err := q.Query(ctx, `SELECT i.item_key,i.source_path,i.component_name,i.screen_ids,i.node_id<>'' AND i.snapshot<>'' AND i.capture IS NOT NULL
 FROM ui_items i JOIN projects p ON p.repository_id=i.repository_id WHERE p.id=$1 AND i.inventory_project=p.id`, project)
	if err != nil {
		return err
	}
	declared, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return err
	}
	items := map[string]item{}
	// One file can define several components. Its demos count only when every component has one.
	names := map[string]map[string]bool{}
	for _, i := range declared {
		items[i.Key] = i
		if i.Name != "" {
			if names[i.Source] == nil {
				names[i.Source] = map[string]bool{}
			}
			names[i.Source][i.Name] = true
		}
	}
	owners := map[string][]string{}
	for _, part := range out.Parts {
		if part.Capability != web.ImportPart_IMPORT_PART_INTERFACE || part.InventoryPending || isEmptyPart(part) {
			continue
		}
		if part.ComponentId != "" {
			i := items[part.ComponentId]
			built := i.Captured || demos[i.Source] > 0 && demos[i.Source] >= len(names[i.Source])
			part.ComponentsBuilt = measure(oneIf(built), 1, true)
			continue
		}
		i, found := items[part.ScreenId]
		// A missing screen or state of the inventory has no item. Its part carries the agreed name.
		screens := []string{part.ScreenId}
		if found {
			screens = strings.Split(i.Screens, ",")
		}
		built := i.Captured || slices.ContainsFunc(screens, func(id string) bool { return pages[id] })
		part.ScreensBuilt = measure(oneIf(built), 1, built)
		for _, id := range screens {
			screen, _, _ := strings.Cut(id, "/")
			if screen != "" && !slices.Contains(owners[screen], part.Component) {
				owners[screen] = append(owners[screen], part.Component)
			}
		}
	}
	tasks, err := buildTasks(ctx, q, project)
	if err != nil {
		return err
	}
	for _, a := range assigned {
		cells := map[string]bool{}
		for id := range a.screens {
			for _, cell := range owners[id] {
				cells[cell] = true
			}
		}
		work := tasks[a.sprint]
		if work == nil {
			work = measure(0, 0, true)
		}
		if len(a.screens) == 0 {
			// The states of a component have their own record, so these tasks stand for nothing else.
			work = nil
			cells = componentCells(extras, a.components, sources)
		}
		for _, cell := range slices.Sorted(maps.Keys(cells)) {
			out.BuildWork = append(out.BuildWork, &web.ImportBuildWork{SprintId: a.sprint, Component: cell, Tasks: work})
		}
	}
	return nil
}

// componentCells returns the selected interface paths of the components. Without a recorded source file
// they belong to every selected path, as the screens of an inventory without paths do.
func componentCells(extras *web.ImportExtras, ids []string, sources map[string]string) map[string]bool {
	every, cells := map[string]bool{}, map[string]bool{}
	for _, cell := range nowInterface(extras) {
		every[cell.Component] = true
	}
	located := false
	for _, id := range ids {
		if source := sources[id]; source != "" {
			located = true
			if cell := progressComponent(extras, web.ImportPart_IMPORT_PART_INTERFACE, path.Dir(source)); every[cell] {
				cells[cell] = true
			}
		}
	}
	if !located {
		return every
	}
	return cells
}

func oneIf(yes bool) int {
	if yes {
		return 1
	}
	return 0
}

// builtPages reads the mockup record. It returns the screens, and their states as "screen/state", that have
// a page at the recorded commit, the number of components with a separate demo in each source file, and the
// source file of each component.
func builtPages(ctx context.Context, q querier, project string) (map[string]bool, map[string]int, map[string]string, error) {
	raw, err := importMockupRecord(ctx, q, project)
	if err != nil {
		return nil, nil, nil, err
	}
	var record link.RecordMocksRequest
	if err := proto.Unmarshal(raw, &record); err != nil {
		return nil, nil, nil, err
	}
	pages, demos, sources := map[string]bool{}, map[string]int{}, map[string]string{}
	for _, screen := range record.Screens {
		pages[screen.Id] = screen.Path != ""
		for _, state := range screen.States {
			pages[screen.Id+"/"+state.Name] = state.Path != ""
		}
	}
	for _, c := range record.Components {
		sources[c.Id] = c.SourcePath
		if c.SourcePath != "" && c.DemoPath != "" && c.DemoPath != c.SourcePath {
			demos[c.SourcePath]++
		}
	}
	return pages, demos, sources, nil
}

// buildTasks counts the tasks of each sprint without its reviews, because a review builds no screen.
func buildTasks(ctx context.Context, q querier, project string) (map[string]*web.ImportMeasure, error) {
	rows, err := q.Query(ctx, `SELECT sprint_id,count(*),count(*) FILTER (WHERE state='done') FROM tasks
 WHERE project_id=$1 AND kind<>$2 AND state<>'dropped' GROUP BY sprint_id`, project, int32(web.TaskKind_TASK_KIND_REVIEW))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := map[string]*web.ImportMeasure{}
	for rows.Next() {
		var sprint string
		var total, done int
		if err := rows.Scan(&sprint, &total, &done); err != nil {
			return nil, err
		}
		tasks[sprint] = measure(done, total, true)
	}
	return tasks, rows.Err()
}
