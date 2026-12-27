package board

import (
	"context"
	"slices"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"google.golang.org/protobuf/proto"
)

type inventoryBudget struct {
	selected map[string]bool
	retained []string
}

func projectInventoryBudget(ctx context.Context, q querier, project string, items map[int]statementRow) (inventoryBudget, error) {
	selected, err := selectedInterfacePaths(ctx, q, project)
	budget := inventoryBudget{selected: selected}
	// Read the record only if its actual identifier lengths can change
	// the answer. A small import fits even at maximum width.
	if err != nil || checkImportCapacity(items, budget) == nil {
		return budget, err
	}
	raw, err := importMockupRecord(ctx, q, project)
	if err != nil {
		return budget, err
	}
	var record linkv1.RecordMocksRequest
	if err := proto.Unmarshal(raw, &record); err != nil {
		return budget, err
	}
	for _, screen := range record.Screens {
		budget.retained = append(budget.retained, screen.Id)
	}
	return budget, nil
}

// At approval the paths and named screens are known, but the team has
// yet to enumerate a count-only target or decide which screens are shared.
// Budget the actual path bytes, full-width unnamed IDs and the longest
// compact subset per path. A sole path always uses * for the entire list.
func (b inventoryBudget) screenBytes(required map[string]bool, count int) int {
	if count == 0 {
		return 0
	}
	size := len("Screens: ") + count - 1 + (count-len(required))*64
	for id := range required {
		size += len(id)
	}
	// A combined count includes the existing record. If only a subset
	// is required, the team has not yet said which screens it will keep.
	var retained, savings int
	for _, id := range b.retained {
		if !required[id] {
			retained++
			savings += 64 - len(id)
		}
	}
	if retained <= count-len(required) {
		size -= savings
	}
	refs := "*"
	if count > 1 && len(b.selected) > 1 {
		// All but the shortest reference (#1). The full set uses *.
		var positions []string
		for i := 2; i <= count; i++ {
			positions = append(positions, "#"+strconv.Itoa(i))
		}
		refs = strings.Join(positions, ",")
	}
	for path := range b.selected {
		size += len("\nScreen path: ") + len(refs) + len(" = ") + len(path)
	}
	return size
}

// The inventory output is immutable after the team moves to decompose.
// Positions refer to the saved list, never to a later mockup revision.
func inventoryScreenPaths(text string) (map[string][]string, error) {
	ids := inventoryScreens(text)
	paths := map[string][]string{}
	for line := range strings.SplitSeq(text, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "Screen path:")
		if !ok {
			continue
		}
		list, component, ok := strings.Cut(value, " = ")
		component = strings.TrimSpace(component)
		if !ok || component == "" {
			return nil, invalid("Use a line like Screen path: home, settings = apps/web for each interface cell set to Now.")
		}
		keys := strings.Split(list, ",")
		if strings.TrimSpace(list) == "*" {
			if len(ids) == 0 {
				return nil, invalid("Screen path: * requires a nonempty Screens: list.")
			}
			keys = ids
		}
		for _, key := range keys {
			id := strings.TrimSpace(key)
			if position, ok := strings.CutPrefix(id, "#"); ok {
				n, err := strconv.Atoi(position)
				if err != nil || n < 1 || n > len(ids) || strconv.Itoa(n) != position {
					return nil, invalid("A screen position starts at #1 and must refer to an entry on the Screens: line.")
				}
				id = ids[n-1]
			} else if !slices.Contains(ids, id) {
				return nil, invalid("Each Screen path: identifier must appear on the Screens: line.")
			}
			if slices.Contains(paths[id], component) {
				return nil, invalid("Each screen needs a nonempty identifier and can appear only once per path.")
			}
			paths[id] = append(paths[id], component)
		}
	}
	return paths, nil
}

func selectedInterfacePaths(ctx context.Context, q querier, project string) (map[string]bool, error) {
	var raw string
	if err := q.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id=$1", project).Scan(&raw); err != nil {
		return nil, err
	}
	extras, err := importscope.DecodeExtras(raw)
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, cell := range extras.GetCells() {
		if cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE {
			selected[cell.Component] = true
		}
	}
	return selected, nil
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
	selected, err := selectedInterfacePaths(ctx, q, project)
	if err != nil {
		return err
	}
	for _, components := range paths {
		for _, component := range components {
			if !selected[component] {
				return invalid("Each Screen path: line needs the exact path of an interface cell set to Now in Extras.")
			}
		}
	}
	if len(selected) > 0 {
		for _, id := range ids {
			if len(paths[id]) == 0 {
				return invalid("Screen " + id + " is unmapped. Include every screen on a Screen path: line, for example Screen path: home, settings = apps/web. Repeat shared identifiers for each applicable interface cell set to Now.")
			}
		}
	}
	return nil
}
