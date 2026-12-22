package importscope

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// Deferred is the live import's pinned scope for an ordinary work project.
// Keep all cells so a nested Now or Skip choice excludes its subtree.
type Deferred struct {
	Import, Repository string
	cells              []*web.ImportExtraChoice
}

// Project IDs are time ordered. Keep registrations and original captures
// on the newest live import with a decision, even if it defers nothing.
func ForWork(ctx context.Context, q machines.Querier, project string) (Deferred, error) {
	var d Deferred
	var raw string
	err := q.QueryRow(ctx, `SELECT i.id,i.repository_id,i.import_extras
 FROM projects w JOIN projects i ON i.repository_id=w.repository_id
 WHERE w.id=$1 AND w.kind='work' AND w.import_request_id IS NULL AND NOT w.archived AND NOT w.deleted
 AND i.kind='import' AND NOT i.archived AND NOT i.deleted AND i.import_extras<>''
 ORDER BY i.id DESC LIMIT 1`, project).Scan(&d.Import, &d.Repository, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deferred{}, nil
	}
	if err != nil {
		return Deferred{}, err
	}
	e, err := DecodeExtras(raw)
	if err != nil || e == nil {
		return Deferred{}, err
	}
	d.cells = e.Cells
	return d, nil
}

// Has avoids looking up a definition or preview when no cell defers that part.
func (d Deferred) Has(part web.ImportPart) bool {
	return slices.ContainsFunc(d.cells, func(c *web.ImportExtraChoice) bool {
		return c.Part == part && c.Timing == web.ImportExtraChoice_TIMING_AS_YOU_GO
	})
}

// Component uses directory boundaries and the scanner's Root convention.
func (d Deferred) Component(file string, part web.ImportPart) string {
	if !fs.ValidPath(file) || file == "." || strings.Contains(file, "\\") {
		return ""
	}
	var owner string
	var deferred bool
	dir := path.Dir(file)
	for _, c := range d.cells {
		if part != c.Part || len(c.Component) <= len(owner) {
			continue
		}
		if importpaths.OwnsDirectory(c.Component, dir) {
			owner = c.Component
			deferred = c.Timing == web.ImportExtraChoice_TIMING_AS_YOU_GO
		}
	}
	if !deferred {
		return ""
	}
	return owner
}

// TestComponents supplies the same bounded package check used at import.
func (d Deferred) TestComponents() map[string]bool {
	paths := map[string]bool{}
	for _, cell := range d.cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			paths[cell.Component] = cell.Timing == web.ImportExtraChoice_TIMING_AS_YOU_GO
		}
	}
	return paths
}
