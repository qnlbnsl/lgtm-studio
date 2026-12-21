package importscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"google.golang.org/protobuf/proto"
)

type Original struct{ Source, Entry, State string }

// Originals maps a saved sample page to the product source, which can
// live far from the HTML file. A stand-alone component uses its own demo.
func (d Deferred) Originals(m *link.RecordMocksRequest) []Original {
	var out []Original
	add := func(file, entry, state string) {
		if d.Component(file, web.ImportPart_IMPORT_PART_INTERFACE) != "" {
			out = append(out, Original{file, entry, state})
		}
	}
	for _, screen := range m.GetScreens() {
		if screen.Kind != link.ScreenKind_SCREEN_KIND_DESKTOP {
			continue
		}
		entry := "screen:" + screen.Id
		sources := []string{screen.Path}
		for _, part := range m.Components {
			if slices.Contains(part.ScreenIds, screen.Id) {
				sources = append(sources, part.SourcePath)
			}
		}
		for _, source := range sources {
			add(source, entry, "")
			for _, state := range screen.States {
				add(source, entry, state.Name)
			}
		}
	}
	for _, part := range m.GetComponents() {
		if len(part.ScreenIds) == 0 && part.DemoPath != "" {
			add(part.SourcePath, "component:"+part.Id, "")
		}
	}
	return out
}

// BeforeEdit is read-only so that start_worker can refuse before it creates
// a worker. A missing preview is a prerequisite, never evidence of capture.
func BeforeEdit(ctx context.Context, q machines.Querier, project string, files []string) (string, error) {
	d, err := ForWork(ctx, q, project)
	if err != nil || !d.Screens {
		return "", err
	}
	selected := map[string]bool{}
	for _, file := range files {
		file = strings.TrimPrefix(file, "./")
		if d.Component(file, web.ImportPart_IMPORT_PART_INTERFACE) != "" {
			selected[file] = true
		}
	}
	if len(selected) == 0 {
		return "", nil
	}
	var paths string
	if err := q.QueryRow(ctx, `SELECT coalesce((SELECT screen_paths FROM import_discovery WHERE project_id=$1 AND part='architecture'),'[]')`, d.Import).Scan(&paths); err != nil {
		return "", err
	}
	var screens []string
	if err := json.Unmarshal([]byte(paths), &screens); err != nil {
		return "", err
	}
	var raw []byte
	err = q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var m link.RecordMocksRequest
	if err := proto.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	rows, err := q.Query(ctx, "SELECT source_paths,entry,state_name FROM import_screen_captures WHERE import_id=$1", d.Import)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	saved := map[Original]bool{}
	covered := map[string]bool{}
	for rows.Next() {
		var o Original
		var rawPaths string
		if err := rows.Scan(&rawPaths, &o.Entry, &o.State); err != nil {
			return "", err
		}
		var sources []string
		if err := json.Unmarshal([]byte(rawPaths), &sources); err != nil {
			return "", err
		}
		for _, source := range sources {
			o.Source = source
			saved[o] = true
			if o.State == "" && strings.HasPrefix(o.Entry, "screen:") {
				covered[source] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	for _, o := range d.Originals(&m) {
		if selected[o.Source] && !saved[o] {
			kind, id, _ := strings.Cut(o.Entry, ":")
			return fmt.Sprintf("Before editing %q, the lead must use read_design_record kind preview with screenshot true, %s_id %q, state %q (omit an empty state), on desktop without clicks or style changes. Keep the original in the work's design.", o.Source, kind, id, o.State), nil
		}
	}
	for _, file := range screens {
		if selected[file] && !covered[file] {
			return fmt.Sprintf("Before editing %q, the lead must record the original sample-data page with record_mocks, linking source_path to screen_ids. Capture it with read_design_record kind preview and screenshot true.", file), nil
		}
	}
	return "", nil
}
