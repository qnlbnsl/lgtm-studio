package importscope

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// maxFindings bounds what one approval names, and maxStatementCells what one statement declares.
const (
	maxFindings       = 16
	maxStatementCells = 512
)

// Requirement is what one statement of a direct import declares. Its text plays no part here: the
// limits of the work are the saved Extras and the permissions, and each of them is checked where
// the work happens.
type Requirement struct {
	Number int
	Scope  *link.StatementScope
	// Exclusion is a statement of what the import leaves out. It declares no scope.
	Exclusion bool
	// Pending is a proposal that the owner has not decided. It may declare a scope.
	Pending bool
}

// Choice is what the owner chose for a direct import, and the scan that the choice was made from.
type Choice struct {
	// Direct is false for a project without a starting commit, which has no Extras.
	Direct    bool
	extras    *web.ImportExtras
	inventory *web.RepositoryInventory
}

func ReadChoice(ctx context.Context, q rowReader, project string) (c Choice, err error) {
	var raw, inventory, head string
	err = q.QueryRow(ctx, "SELECT coalesce(import_start_commit,''),coalesce(import_extras,''),coalesce(import_extras_inventory,'') FROM projects WHERE id=$1", project).
		Scan(&head, &raw, &inventory)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Direct = head != ""
	c.inventory = PinnedInventory(inventory, head)
	c.extras, err = DecodeExtras(raw)
	return c, err
}

// Extras is the saved selection, and nil before the owner saved one.
func (c Choice) Extras() *web.ImportExtras { return c.extras }

// Declaration says why the tool refuses what a statement declares. name is how the refusal calls the statement.
func (c Choice) Declaration(name string, r Requirement) string {
	switch {
	case !c.Direct:
		if r.Scope != nil {
			return name + " declares a scope. Only a direct import takes one."
		}
		return ""
	case r.Exclusion:
		if r.Scope != nil {
			return name + " is an exclusion, which declares no scope."
		}
		return ""
	case !r.Scope.GetGuide() && !r.Scope.GetOriginalDesign() && len(r.Scope.GetCells()) == 0:
		if r.Pending {
			return ""
		}
		return name + " declares no scope. Set scope to guide, original_design or the cells that it delivers. Send work beyond the saved Extras as a proposal."
	case len(r.Scope.Cells) > maxStatementCells:
		return fmt.Sprintf("%s declares more than %d cells.", name, maxStatementCells)
	}
	for _, cell := range r.Scope.Cells {
		if part(cell.Part) == "" {
			return name + " declares a cell without the part tests or interface."
		}
		if c.inventory == nil {
			return "The scan of the starting commit is missing, so " + name + " cannot name a component."
		}
		if !c.known(cell.Component) {
			return fmt.Sprintf("%s declares %q, which is no component of the inventory in read_import_extras. Use the exact name.", name, cut(cell.Component))
		}
	}
	return ""
}

// Incomplete says why the lead cannot confirm these requirements yet. The lead corrects them itself, so
// nothing here waits for the owner.
func (c Choice) Incomplete(requirements []Requirement) string {
	if c.inventory == nil {
		return "The scan of the starting commit is missing, so the scope cannot be confirmed."
	}
	guide := false
	covered := map[string]bool{}
	for _, r := range requirements {
		if refusal := c.Declaration(fmt.Sprintf("Statement %d", r.Number), r); refusal != "" {
			return refusal
		}
		// A proposal covers its cells too: the owner decides whether this work changes.
		guide = guide || r.Scope.GetGuide() && !r.Pending
		for _, cell := range r.Scope.GetCells() {
			covered[key(cell.Component, cell.Part)] = true
		}
	}
	if !guide {
		return "No statement covers the repository guide. Set guide in the scope of the statement that delivers it."
	}
	for _, cell := range c.extras.GetCells() {
		if cell.Timing == web.ImportExtraChoice_TIMING_NOW && !covered[key(cell.Component, cell.Part)] {
			return fmt.Sprintf("No statement covers the %s of %s, which Extras import now.", part(cell.Part), cell.Component)
		}
	}
	return ""
}

// Outside returns the proposals and the declared cells that the saved Extras do not hold, one sentence for
// each. The saved Extras approve the requirements when it returns nothing.
func (c Choice) Outside(requirements []Requirement) []string {
	var found []string
	add := func(format string, args ...any) {
		if sentence := fmt.Sprintf(format, args...); len(found) < maxFindings && !slices.Contains(found, sentence) {
			found = append(found, sentence)
		}
	}
	for _, r := range requirements {
		if r.Pending {
			add("Statement %d is a proposal.", r.Number)
			continue
		}
		for _, cell := range c.beyond(r) {
			held := slices.ContainsFunc(c.extras.Cells, func(saved *web.ImportExtraChoice) bool {
				return saved.Component == cell.Component && saved.Part == cell.Part
			})
			end := "hold"
			if held {
				end = "import now"
			}
			add("Statement %d includes the %s of %s, which Extras do not %s.", r.Number, part(cell.Part), cell.Component, end)
		}
	}
	return found
}

// Beyond reports that a requirement declares a cell that the saved Extras do not import now.
func (c Choice) Beyond(r Requirement) bool { return len(c.beyond(r)) > 0 }

func (c Choice) beyond(r Requirement) []*link.StatementCell {
	if c.extras == nil || r.Exclusion {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(r.Scope.GetCells()), func(cell *link.StatementCell) bool {
		return slices.ContainsFunc(c.extras.Cells, func(saved *web.ImportExtraChoice) bool {
			return saved.Component == cell.Component && saved.Part == cell.Part && saved.Timing == web.ImportExtraChoice_TIMING_NOW
		})
	})
}

func (c Choice) known(name string) bool {
	for _, group := range c.inventory.GetComponents() {
		if group.Name == name || slices.ContainsFunc(group.Subpaths, func(sub *web.ImportSubpath) bool { return sub.Name == name }) {
			return true
		}
	}
	return false
}

func key(component string, p web.ImportPart) string { return fmt.Sprintf("%d %s", p, component) }

// part names an extra, and nothing for a part that Extras do not offer.
func part(p web.ImportPart) string {
	switch p {
	case web.ImportPart_IMPORT_PART_INTERFACE:
		return "user interface"
	case web.ImportPart_IMPORT_PART_TESTS:
		return "tests"
	}
	return ""
}

// cut bounds a name that the lead wrote before a refusal repeats it.
func cut(name string) string {
	if runes := []rune(name); len(runes) > 128 {
		return string(runes[:128])
	}
	return name
}

// EncodeScope is the stored form of a declaration. An absent declaration is stored as empty text.
func EncodeScope(scope *link.StatementScope) (string, error) {
	if scope == nil {
		return "", nil
	}
	raw, err := protojson.Marshal(scope)
	return string(raw), err
}

func DecodeScope(raw string) (*link.StatementScope, error) {
	if raw == "" {
		return nil, nil
	}
	scope := new(link.StatementScope)
	return scope, protojson.Unmarshal([]byte(raw), scope)
}
