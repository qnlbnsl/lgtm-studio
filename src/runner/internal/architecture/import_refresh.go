package architecture

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// Refresh rechecks the watched branch and commit after the server collected
// the saved observations. No repository content is read from the working tree.
func (m *Manager) Refresh(ctx context.Context, root string, in *link.ImportRefresh) (*link.ImportRemainder, error) {
	if in.GetRequest().GetImportSince() == "" || in.GetComparison().GetRevision() == "" || in.Comparison.Branch == "" {
		return nil, ErrBadJob
	}
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	branch, err := gitOutput(ctx, resolved, "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil || strings.TrimSpace(string(branch)) != in.Comparison.Branch {
		return nil, ErrNotCheckout
	}
	head, err := gitOutput(ctx, resolved, "rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(string(head)) != in.Comparison.Revision {
		return nil, ErrNotCheckout
	}
	// The initial history frame may lack room for the complete inventory.
	// Its second, streamed pass has every distinct component and route source.
	if !in.Incomplete && len(in.Items) > 0 && len(in.Request.ImportComponents) == 0 && len(in.Comparison.ImportCommits) > 0 {
		complete := refreshSources(in)
		analyzeImportComponents(ctx, resolved, complete.Request, complete.Comparison)
		return refreshImpact(complete), nil
	}
	return refreshImpact(in), nil
}

func refreshSources(in *link.ImportRefresh) *link.ImportRefresh {
	req := &link.ArchitectureProbe{ImportSince: in.Request.ImportSince}
	files := map[string]bool{}
	components := map[component]bool{}
	for _, item := range in.Items {
		if item.SourcePath == "" {
			return in
		}
		files[item.SourcePath] = true
		if item.Route != "" {
			continue
		}
		id := component{item.SourcePath, item.Name}
		if components[id] {
			continue
		}
		components[id] = true
		if len(components) > importlimits.Components {
			return in
		}
		req.ImportComponents = append(req.ImportComponents, &link.ImportComponent{SourcePath: item.SourcePath, Name: item.Name})
	}
	req.ImportDependencySources = slices.Sorted(maps.Keys(files))
	reply := &link.ArchitectureProbeReply{Revision: in.Comparison.Revision, Branch: in.Comparison.Branch, ImportCompared: in.Comparison.ImportCompared, ImportCommitsTruncated: in.Comparison.ImportCommitsTruncated, ImportCommits: in.Comparison.ImportCommits}
	return &link.ImportRefresh{Request: req, Comparison: reply, Selection: in.Selection, Items: in.Items, CoveredPaths: in.CoveredPaths, Mocks: in.Mocks}
}

// The runner returns both the affected cells and explicit permission to
// advance unrelated evidence. A truncated history never grants exceptions.
func refreshImpact(in *link.ImportRefresh) *link.ImportRemainder {
	request, probe, extras := in.Request, in.Comparison, in.Selection
	left := &link.ImportRemainder{Revision: probe.Revision}
	if !probe.ImportCompared || probe.ImportCommitsTruncated || in.Incomplete {
		left.Architecture = true
		for _, cell := range extras.GetCells() {
			if cell.Timing == webv1.ImportExtraChoice_TIMING_NOW {
				left.Cells = append(left.Cells, cell)
			}
		}
		return left
	}
	covered := map[string]bool{}
	for _, path := range in.CoveredPaths {
		covered[path] = true
	}
	var affected map[string]bool
	if len(in.Items) == 0 {
		affected = map[string]bool{}
	} else if classified := classifiedComponents(request, probe, extras); classified != nil {
		independent := probe.IndependentSources
		if len(probe.ChangedComponents) == 0 {
			independent = request.ImportDependencySources
		}
		left.UnaffectedUiKeys, affected = unaffectedUI(in, classified, independent)
	}
	dependencies := map[string]bool{}
	if affected == nil {
		for _, file := range request.ImportDependencySources {
			dependencies[file] = true
		}
		for _, item := range in.Items {
			dependencies[item.SourcePath] = true
		}
	}
	outsideChanges(probe.ImportCommits, covered, extras, left, affected, dependencies)
	for _, cell := range extras.GetCells() {
		if cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && !slices.Contains(left.Cells, cell) {
			left.UnaffectedCells = append(left.UnaffectedCells, cell)
		}
	}
	return left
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
func independentScreens(record *link.RecordMocksRequest, classified map[component]bool) map[string]bool {
	if record == nil {
		return nil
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
			return nil
		}
		delete(unmapped, id)
		for _, screen := range c.ScreenIds {
			delete(safe, screen)
		}
	}
	if len(unmapped) > 0 {
		return nil
	}
	return safe
}

// A stale dependency invalidates every enclosing component and every
// incoming interaction. Process the reverse edges once, including cycles.
func unaffectedUI(in *link.ImportRefresh, classified map[component]bool, independent []string) ([]string, map[string]bool) {
	safe := independentScreens(in.Mocks, classified)
	since := in.Request.ImportSince
	byKey := map[string]*link.ImportRefreshItem{}
	for _, item := range in.Items {
		if item.Key == "" || byKey[item.Key] != nil {
			return nil, nil
		}
		byKey[item.Key] = item
	}
	incoming := map[string][]string{}
	stale := map[string]bool{}
	var queue []string
	invalidate := func(key string) {
		if !stale[key] {
			queue = append(queue, key)
			stale[key] = true
		}
	}
	sources := map[string]bool{}
	for _, file := range independent {
		sources[file] = true
	}
	for _, item := range in.Items {
		current := item.Captured && item.SourceCommit != "" && item.SourcePath != "" && (item.SourceCommit == since || item.VerifiedThrough == since)
		if item.Route == "" {
			changed, analyzed := classified[component{item.SourcePath, item.Name}]
			current = current && item.Name != "" && !changed && (analyzed || sources[item.SourcePath])
		} else {
			current = current && sources[item.SourcePath] && len(item.ScreenIds) > 0
			for _, id := range item.ScreenIds {
				current = current && id != "" && safe[id]
			}
		}
		for _, key := range item.Instances {
			if byKey[key] == nil || byKey[key].Route != "" || item.Key == key {
				current = false
			}
			incoming[key] = append(incoming[key], item.Key)
		}
		for _, key := range item.Destinations {
			if byKey[key] == nil || byKey[key].Route == "" {
				current = false
			}
			incoming[key] = append(incoming[key], item.Key)
		}
		if !current {
			invalidate(item.Key)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, key := range incoming[queue[i]] {
			invalidate(key)
		}
	}
	affected := map[string]bool{}
	kept := map[string]bool{}
	for _, item := range in.Items {
		if stale[item.Key] {
			affected[item.Cell] = true
		} else {
			kept[item.Key] = true
		}
	}
	return slices.Sorted(maps.Keys(kept)), affected
}

// A nested component owns its files even when the owner skipped it.
// Use the same boundary for the comparison and the subsequent refresh.
func ownsImportFile(extras *webv1.ImportExtras, cell *webv1.ImportExtraChoice, file string) bool {
	dir := path.Dir(file)
	return importpaths.OwnsDirectory(cell.Component, dir) && !slices.ContainsFunc(extras.Cells, func(c *webv1.ImportExtraChoice) bool {
		return c.Part == cell.Part && len(c.Component) > len(cell.Component) && importpaths.OwnsDirectory(c.Component, dir)
	})
}

// outsideChanges adds the changed cells and paths to the remainder.
func outsideChanges(commits []*link.ArchitectureScanCommit, covered map[string]bool, extras *webv1.ImportExtras, left *link.ImportRemainder, affected, dependencies map[string]bool) {
	seen := map[string]bool{}
	for _, commit := range commits {
		for _, file := range commit.Paths {
			if seen[file] {
				continue
			}
			seen[file] = true
			hit := covered[file]
			if hit {
				left.Architecture = true
			}
			for _, cell := range extras.GetCells() {
				if cell.Timing != webv1.ImportExtraChoice_TIMING_NOW {
					continue
				}
				shared := cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && (affected[cell.Component] || affected == nil && (dependencies[file] || interfaceInput(file)))
				if !shared && !ownsImportFile(extras, cell, file) {
					continue
				}
				hit = true

				if !slices.ContainsFunc(left.Cells, func(c *webv1.ImportExtraChoice) bool { return c.Component == cell.Component && c.Part == cell.Part }) {
					left.Cells = append(left.Cells, cell)
				}
			}
			if hit {

				if len(left.ChangedPaths) < 20 && len(file) <= 1024 {
					left.ChangedPaths = append(left.ChangedPaths, file)
				}
			}
		}
	}

}
