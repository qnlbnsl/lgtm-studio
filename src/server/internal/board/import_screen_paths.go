package board

import (
	"context"
	"slices"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
)

// The inventory output is immutable after the team moves to decompose.
// Group IDs by path so a large inventory need not repeat long paths.
// A shared screen occurs once on Screens: and once per applicable path here.
func inventoryScreenPaths(text string) (map[string][]string, error) {
	paths := map[string][]string{}
	for line := range strings.SplitSeq(text, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "Screen path:")
		if !ok {
			continue
		}
		list, component, ok := strings.Cut(value, " = ")
		component = strings.TrimSpace(component)
		if !ok || component == "" {
			return nil, invalid("Use a line like Screen path: home, settings = apps/web for each selected interface path.")
		}
		for key := range strings.SplitSeq(list, ",") {
			id := strings.TrimSpace(key)
			if id == "" || slices.Contains(paths[id], component) {
				return nil, invalid("Each screen needs a nonempty identifier and can appear only once per path.")
			}
			paths[id] = append(paths[id], component)
		}
	}
	return paths, nil
}

func checkScreenPaths(ctx context.Context, q querier, project, text string) error {
	paths, err := inventoryScreenPaths(text)
	if err != nil {
		return err
	}
	ids := inventoryScreens(text)
	if len(ids) == 0 && len(paths) == 0 {
		return nil
	}
	var raw string
	if err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1", project).Scan(&raw); err != nil {
		return err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, cell := range extras.GetCells() {
		if cell.Selected && cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE {
			selected[cell.Component] = true
		}
	}
	for id, components := range paths {
		if !slices.Contains(ids, id) {
			return invalid("Each Screen path: identifier must appear on the Screens: line.")
		}
		for _, component := range components {
			if !selected[component] {
				return invalid("Each Screen path: line needs an exact selected interface path from Extras.")
			}
		}
	}
	if len(selected) > 0 {
		for _, id := range ids {
			if len(paths[id]) == 0 {
				return invalid("Include every screen on a Screen path: line, for example Screen path: home, settings = apps/web. Repeat shared identifiers for each applicable selected interface path.")
			}
		}
	}
	return nil
}
