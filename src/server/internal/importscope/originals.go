package importscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"google.golang.org/protobuf/proto"
)

type Original struct{ Source, Entry, State, Page string }

// Originals maps a saved sample page to the product source, which can
// live far from the HTML file. A stand-alone component uses its own demo.
func (d Deferred) Originals(m *linkv1.RecordMocksRequest) []Original {
	var out []Original
	add := func(file, entry, state, page string) {
		if d.Component(file, web.ImportPart_IMPORT_PART_INTERFACE) != "" {
			out = append(out, Original{file, entry, state, page})
		}
	}
	for _, screen := range m.GetScreens() {
		if screen.Kind != linkv1.ScreenKind_SCREEN_KIND_DESKTOP {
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

// Unanswered is a refusal because no machine answered a question. The next try asks again.
type Unanswered struct{ Sentence string }

func (e *Unanswered) Error() string { return e.Sentence }

// Machines asks a connected machine.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
}

// OriginalGuard keeps the original screens of an import that defers its interface.
type OriginalGuard struct{ Machines Machines }

// BeforeEdit is read-only so that start_worker can refuse before it creates
// a worker. A missing preview is a prerequisite, never evidence of capture.
func (g OriginalGuard) BeforeEdit(ctx context.Context, q machines.Querier, project string, files []string) (string, error) {
	d, err := ForWork(ctx, q, project)
	if err != nil || !d.Has(web.ImportPart_IMPORT_PART_INTERFACE) {
		return "", err
	}
	selected := map[string]bool{}
	for _, name := range files {
		// A task that was stored earlier can hold another spelling.
		file, ok := importpaths.File(name)
		if !ok {
			return fmt.Sprintf("Studio cannot tell which file \"%s\" is. Name it by its path from the root of the repository.", name), nil
		}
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
	var m linkv1.RecordMocksRequest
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
	var open []string
	for _, file := range slices.Sorted(maps.Keys(selected)) {
		if importpaths.MayDrawScreen(file) && !captured[file] {
			open = append(open, file)
		}
	}
	if len(open) == 0 {
		return "", nil
	}
	// Without a map, only a file that the starting commit holds has an original.
	tracked, reason, err := g.tracked(ctx, q, d.Import, project, open)
	if err != nil {
		return "", err
	}
	if reason != "" {
		return "", &Unanswered{fmt.Sprintf("Studio could not check whether %q existed when the import started. %s Try again.", open[0], reason)}
	}
	for i, file := range open {
		if tracked[i] != "" {
			return fmt.Sprintf(record+" The import has no finished map, so Studio cannot tell whether this file is a screen. Link it to the screen that shows it.", file), nil
		}
	}
	return "", nil
}

type trackedFiles struct {
	objects []string
	reason  string
}

// tracked returns the object of each file at the commit that the import started from, or an empty text
// for a file that the commit lacks. Without an answer it returns the reason.
func (g OriginalGuard) tracked(ctx context.Context, q machines.Querier, imported, project string, files []string) ([]string, string, error) {
	var commit string
	if err := q.QueryRow(ctx, "SELECT coalesce(import_start_commit,'') FROM projects WHERE id=$1", imported).Scan(&commit); err != nil {
		return nil, "", err
	}
	if commit == "" {
		// No machine can answer, so each file counts as one that existed.
		return slices.Repeat([]string{"unknown"}, len(files)), "", nil
	}
	// The checkout of the import holds the commit. The checkout of the work can hold it too, on a machine
	// that is still connected.
	rows, err := q.Query(ctx, `SELECT f.machine_id,f.resolved_path FROM projects p JOIN repository_folders f ON f.id=p.folder_id
 WHERE p.id=$1 OR p.id=$2 ORDER BY p.id=$1 DESC`, imported, project)
	if err != nil {
		return nil, "", err
	}
	places, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Machine, Path string }])
	if err != nil {
		return nil, "", err
	}
	places = slices.Compact(places)
	answer, ok := link.Ask(ctx, "tracked files\x00"+imported+"\x00"+commit+"\x00"+strings.Join(files, "\x00"), func(ctx context.Context) any {
		reason := "The repository has no checkout."
		for _, place := range places {
			result, err := g.Machines.Call(ctx, place.Machine, machinecalls.Request{Call: &linkv1.MachineCall{CheckoutPath: place.Path,
				Kind: &linkv1.MachineCall_ResolveObjects{ResolveObjects: &linkv1.ResolveObjects{Commit: commit, Paths: files}}}})
			objects := result.Reply.GetResolveObjects().GetObjects()
			switch refused := new(connect.Error); {
			case err == nil && len(objects) == len(files):
				return trackedFiles{objects: objects}
			case errors.As(err, &refused):
				reason = refused.Message()
			case result.Reply.GetError().GetDetail() != "":
				reason = result.Reply.GetError().GetDetail()
			default:
				reason = "The machine did not answer."
			}
		}
		return trackedFiles{reason: reason}
	}).(trackedFiles)
	if !ok {
		return nil, "The machine was not asked yet.", nil
	}
	return answer.objects, answer.reason, nil
}
