package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Each component is requested once regardless of how many states it has.
// A partial inventory must never authorize a narrower comparison.
func importComponents(ctx context.Context, q querier, w importWatch, request *link.ArchitectureProbe) error {
	rows, err := q.Query(ctx, `SELECT DISTINCT source_path,component_name FROM ui_items
 WHERE repository_id=$1 AND inventory_project=$2 ORDER BY source_path,component_name LIMIT $3`, w.Repo, w.Project, importlimits.Components+importlimits.Screens+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		c := new(link.ImportComponent)
		if err := rows.Scan(&c.SourcePath, &c.Name); err != nil {
			return err
		}
		if files := request.ImportDependencySources; len(files) == 0 || files[len(files)-1] != c.SourcePath {
			request.ImportDependencySources = append(files, c.SourcePath)
		}
		if c.Name != "" {
			request.ImportComponents = append(request.ImportComponents, c)
		}
	}
	if len(request.ImportComponents) > importlimits.Components || count > importlimits.Components+importlimits.Screens || !fitsImportProbe(w.Path, request) {
		request.ImportComponents = nil
		request.ImportDependencySources = nil
	}
	// Without the complete history, count every commit as potentially external.
	if !fitsImportProbe(w.Path, request) {
		request.ImportTips = nil
		if !fitsImportProbe(w.Path, request) {
			return errBadReply
		}
	}
	return rows.Err()
}

// Include the checkout path, the identifier assigned by the hub and all wrappers.
func fitsImportProbe(checkout string, request *link.ArchitectureProbe) bool {
	action := &link.ArchitectureCall{Action: &link.ArchitectureCall_Probe{Probe: request}}
	call := &link.MachineCall{CallId: strings.Repeat("0", 36), CheckoutPath: checkout, Kind: &link.MachineCall_Architecture{Architecture: action}}
	return proto.Size(&link.ServeResponse{Down: &link.ServeResponse_Call{Call: call}}) < linkrevision.MessageBytes
}

type component struct{ file, name string }

// Require the entire comparison, including any paths beyond the display
// limit. A name cannot occur in both partitions or on an unrequested path.
func classifiedComponents(request *link.ArchitectureProbe, probe *link.ArchitectureProbeReply, extras *webv1.ImportExtras) map[component]bool {
	// The declaration analysis is local to one module. An apparently
	// unchanged declaration in a second edited module can call the first.
	if len(probe.AnalyzedPaths) == 0 || len(probe.AnalyzedPaths) > 1 && len(probe.ChangedComponents) > 0 {
		return nil
	}
	files := map[string]bool{}
	for _, commit := range probe.ImportCommits {
		for _, file := range commit.Paths {
			// An unrelated backend or documentation edit needs no analysis
			// only outside the selected directories and recorded dependencies.
			if interfaceInput(file) || slices.Contains(request.ImportDependencySources, file) || slices.ContainsFunc(extras.GetCells(), func(cell *webv1.ImportExtraChoice) bool {
				return cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && ownsImportFile(extras, cell, file)
			}) {
				files[file] = true
			}
		}
	}
	for _, file := range probe.AnalyzedPaths {
		if !files[file] {
			return nil
		}
		files[file] = false
	}
	expected := map[component]bool{}
	for _, c := range request.ImportComponents {
		if missing, ok := files[c.SourcePath]; ok && !missing {
			expected[component{c.SourcePath, c.Name}] = true
		}
	}
	result := map[component]bool{}
	for changed, group := range map[bool][]*link.ImportComponent{true: probe.ChangedComponents, false: probe.UnchangedComponents} {
		for _, c := range group {
			id := component{c.GetSourcePath(), c.GetName()}
			if !expected[id] {
				return nil
			}
			delete(expected, id)
			result[id] = changed
			delete(files, id.file)
		}
	}
	if len(expected) != 0 || len(files) != 0 {
		return nil
	}
	independent := map[string]bool{}
	for _, file := range probe.IndependentSources {
		if independent[file] || !slices.Contains(request.ImportDependencySources, file) {
			return nil
		}
		independent[file] = true
	}
	return result
}

// Treat unfamiliar files as potential shared inputs, including fonts,
// data files and styles handled by custom loaders. A direct path match
// inside a selected cell still counts for every type of file.
func interfaceInput(file string) bool {
	switch strings.ToLower(path.Base(file)) {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return false
	}
	return !strings.EqualFold(path.Ext(file), ".go")
}

// Placements alone are incomplete. A component can be drawn directly in
// a screen. Require an explicit association for each changed symbol, and
// do not trust a screen absent from the saved mockup record.
func independentScreens(ctx context.Context, tx *store.Tx, project string, classified map[component]bool) (map[string]bool, error) {
	var record link.RecordMocksRequest
	var raw []byte
	err := tx.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if proto.Unmarshal(raw, &record) != nil {
		return nil, nil
	}
	safe := map[string]bool{}
	for _, s := range record.Screens {
		safe[s.Id] = true
	}
	unmapped := map[component]bool{}
	for id, changed := range classified {
		if changed {
			unmapped[id] = true
		}
	}
	for _, c := range record.Components {
		id := component{c.SourcePath, c.Name}
		if !classified[id] {
			continue
		}
		if len(c.ScreenIds) == 0 {
			return nil, nil
		}
		delete(unmapped, id)
		for _, screen := range c.ScreenIds {
			delete(safe, screen)
		}
	}
	if len(unmapped) > 0 {
		return nil, nil
	}
	return safe, nil
}

func independentCapture(raw []byte, ids string, safe, masters map[string]bool) bool {
	for id := range strings.SplitSeq(ids, ",") {
		if id == "" || !safe[id] {
			return false
		}
	}
	var capture struct {
		Script     *link.UiPageScript
		Placements []*link.UiInstanceNode
	}
	if json.Unmarshal(raw, &capture) != nil || capture.Script.GetRoute() == "" {
		return false
	}
	for _, inst := range capture.Script.Instances {
		if !masters[inst.GetKey()] {
			return false
		}
	}
	for _, inst := range capture.Placements {
		if !masters[inst.GetKey()] {
			return false
		}
	}
	return true
}

// Read components first so every captured instance can be resolved. Read
// the large captures only for screens and discard each before the next.
func unaffectedUI(ctx context.Context, tx *store.Tx, w importWatch, classified map[component]bool, independent []string) ([]string, map[string]bool, error) {
	safe, err := independentScreens(ctx, tx, w.Project, classified)
	if err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT item_key,cell,source_path,component_name,route,screen_ids,source_commit,verified_through,
 CASE WHEN route<>'' AND source_path=ANY($3) THEN capture END FROM ui_items WHERE repository_id=$1 AND inventory_project=$2
 ORDER BY CASE WHEN route='' THEN 0 ELSE 1 END,item_key`, w.Repo, w.Project, independent)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	masters := map[string]bool{}
	affected := map[string]bool{}
	kept := map[string]string{}
	for rows.Next() {
		var key, cell, file, name, route, ids, commit, through string
		var capture []byte
		if err := rows.Scan(&key, &cell, &file, &name, &route, &ids, &commit, &through, &capture); err != nil {
			return nil, nil, err
		}
		current := commit != "" && file != "" && (commit == w.Since || through == w.Since)
		if route == "" {
			changed, analyzed := classified[component{file, name}]
			current = current && name != "" && !changed && (analyzed || slices.Contains(independent, file))
			masters[key] = current
		} else {
			current = current && len(capture) > 0 && independentCapture(capture, ids, safe, masters)
		}
		if current {
			kept[key] = cell
		} else {
			affected[cell] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	// A changed link destination invalidates its incoming clicks, including
	// links in another cell. Walk each edge at most once, even in a cycle.
	links, err := tx.Query(ctx, `SELECT screen_key,destination_key FROM ui_flows
 WHERE repository_id=$1`, w.Repo)
	if err != nil {
		return nil, nil, err
	}
	defer links.Close()
	incoming := map[string][]string{}
	var queue []string
	for links.Next() {
		var from, to string
		if err := links.Scan(&from, &to); err != nil {
			return nil, nil, err
		}
		if _, ok := kept[from]; !ok {
			continue
		}
		incoming[to] = append(incoming[to], from)
		if _, ok := kept[to]; !ok {
			queue = append(queue, from)
		}
	}
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if cell, ok := kept[key]; ok {
			affected[cell] = true
			delete(kept, key)
			queue = append(queue, incoming[key]...)
		}
	}
	return slices.Sorted(maps.Keys(kept)), affected, links.Err()
}
