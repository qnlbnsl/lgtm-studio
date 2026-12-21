package importscope

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// Deferred is the live import's pinned scope for an ordinary work project.
// Finish leaves every cell unselected on this path. The switches enable
// whole columns of the already product-filtered inventory.
type Deferred struct {
	Import, Repository string
	Tests, Screens     bool
	cells              []*web.ImportExtraChoice
}

func ForWork(ctx context.Context, q machines.Querier, project string) (Deferred, error) {
	var d Deferred
	var raw string
	err := q.QueryRow(ctx, `SELECT i.id,i.repository_id,i.import_tests_as_you_go,i.import_screens_as_you_go,i.import_extras
 FROM projects w JOIN projects i ON i.repository_id=w.repository_id
 WHERE w.id=$1 AND w.kind='work' AND w.import_request_id IS NULL AND NOT w.archived AND NOT w.deleted
 AND i.kind='import' AND NOT i.archived AND NOT i.deleted AND (i.import_tests_as_you_go OR i.import_screens_as_you_go)`, project).Scan(&d.Import, &d.Repository, &d.Tests, &d.Screens, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deferred{}, nil
	}
	if err != nil {
		return Deferred{}, err
	}
	e, err := DecodeExtras(raw)
	if err != nil || e.GetPath() != web.ImportExtras_PATH_AS_YOU_GO {
		return Deferred{}, err
	}
	d.cells = e.Cells
	return d, nil
}

// Component uses directory boundaries and the scanner's Root convention.
func (d Deferred) Component(file string, part web.ImportPart) string {
	if !fs.ValidPath(file) || file == "." || strings.Contains(file, "\\") {
		return ""
	}
	if part == web.ImportPart_IMPORT_PART_TESTS && !d.Tests || part == web.ImportPart_IMPORT_PART_INTERFACE && !d.Screens {
		return ""
	}
	var owner string
	for _, c := range d.cells {
		if part != c.Part || len(c.Component) <= len(owner) {
			continue
		}
		if c.Component == "Root" {
			if !strings.Contains(file, "/") {
				owner = c.Component
			}
		} else if strings.HasPrefix(file, c.Component+"/") {
			owner = c.Component
		}
	}
	return owner
}

// TestComponents supplies the same bounded package check used at import.
func (d Deferred) TestComponents() map[string]bool {
	paths := map[string]bool{}
	for _, cell := range d.cells {
		if d.Tests && cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			paths[cell.Component] = true
		}
	}
	return paths
}
