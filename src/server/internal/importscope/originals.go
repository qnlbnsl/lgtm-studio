package importscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"google.golang.org/protobuf/proto"
)

type Original struct{ Source, Entry, State, Page string }

// Originals maps a saved sample page to the product source, which can
// live far from the HTML file. A stand-alone component uses its own demo.
func (d Deferred) Originals(m *link.RecordMocksRequest) []Original {
	var out []Original
	add := func(file, entry, state, page string) {
		if d.Component(file, web.ImportPart_IMPORT_PART_INTERFACE) != "" {
			out = append(out, Original{file, entry, state, page})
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
			add(source, entry, "", screen.Path)
			for _, state := range screen.States {
				add(source, entry, state.Name, state.Path)
			}
		}
	}
	for _, part := range m.GetComponents() {
		if len(part.ScreenIds) == 0 && part.DemoPath != "" {
			add(part.SourcePath, "component:"+part.Id, "", part.DemoPath)
		}
	}
	return out
}

// BeforeEdit is read-only so that start_worker can refuse before it creates
// a worker. A missing preview is a prerequisite, never evidence of capture.
func BeforeEdit(ctx context.Context, q machines.Querier, project string, files []string) (string, error) {
	d, err := ForWork(ctx, q, project)
	if err != nil || !d.Has(web.ImportPart_IMPORT_PART_INTERFACE) {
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
	// Only a finished map tells which files are screens. Without one, each file that can draw a screen counts.
	var paths string
	var known bool
	err = q.QueryRow(ctx, `SELECT screen_paths,state IN ('mapped','reused') FROM import_discovery WHERE project_id=$1 AND part='architecture'`, d.Import).Scan(&paths, &known)
	if errors.Is(err, pgx.ErrNoRows) {
		paths, err = "[]", nil
	}
	if err != nil {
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
	rows, err := q.Query(ctx, "SELECT source_path,entry,state_name,page_path FROM import_screen_sources WHERE import_id=$1", d.Import)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	saved := map[Original]bool{}
	covered, captured := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var o Original
		if err := rows.Scan(&o.Source, &o.Entry, &o.State, &o.Page); err != nil {
			return "", err
		}
		if !selected[o.Source] {
			continue
		}
		saved[o] = true
		if o.State == "" {
			captured[o.Source] = true
			covered[o.Source] = covered[o.Source] || strings.HasPrefix(o.Entry, "screen:")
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
	const record = "Before editing %q, the lead must record the original sample-data page with record_mocks, linking source_path to screen_ids. Capture it with read_design_record kind preview and screenshot true."
	for _, file := range screens {
		if selected[file] && !covered[file] {
			return fmt.Sprintf(record, file), nil
		}
	}
	if known {
		return "", nil
	}
	for _, file := range slices.Sorted(maps.Keys(selected)) {
		if drawsScreens(file) && !captured[file] {
			return fmt.Sprintf(record+" The import has no finished map, so Studio cannot tell whether this file is a screen. Link it to the screen that shows it.", file), nil
		}
	}
	return "", nil
}

// drawsScreens says whether a source file can hold a screen, by its name alone.
func drawsScreens(file string) bool {
	name := strings.ToLower(path.Base(file))
	ext := path.Ext(name)
	switch path.Ext(strings.TrimSuffix(name, ext)) {
	case ".test", ".spec", ".stories", ".story":
		return false
	}
	// Plain JavaScript draws screens too. Its folder tells it apart from the other scripts.
	if ext == ".js" && slices.ContainsFunc(strings.Split(path.Dir(file), "/"), func(folder string) bool {
		return slices.Contains([]string{"screens", "pages", "views", "routes", "components"}, folder)
	}) {
		return true
	}
	return slices.Contains([]string{".tsx", ".jsx", ".vue", ".svelte", ".astro", ".html", ".htm", ".xhtml", ".hbs", ".ejs", ".erb", ".cshtml", ".razor",
		".tmpl", ".gohtml", ".templ", ".twig", ".jinja", ".jinja2", ".j2", ".liquid", ".pug", ".mdx"}, ext) ||
		strings.HasSuffix(name, ".component.ts") || strings.HasSuffix(name, ".blade.php")
}
