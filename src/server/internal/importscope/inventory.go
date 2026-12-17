package importscope

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	Design  = "Record design sources"
	Screens = "Record sample-data mockups"
)

// A random HTML file can be documentation. Use an actual frontend component,
// a mockup directory, or a design document as evidence of visual scope.
func visual(inv *web.RepositoryInventory) bool {
	if len(inv.Designs) > 0 {
		return true
	}
	for _, file := range inv.Mockups {
		if strings.Contains("/"+file, "/mockups/") {
			return true
		}
	}
	for _, c := range inv.Components {
		_, last, ok := strings.Cut(c.Name, "/")
		if !ok {
			last = c.Name
		}
		switch strings.ToLower(last) {
		case "frontend", "webapp", "ui", "screens":
			return true
		}
		for _, f := range c.Examples {
			if strings.HasSuffix(f, ".vue") || strings.HasSuffix(f, ".svelte") || strings.HasSuffix(f, ".tsx") || strings.HasSuffix(f, ".jsx") {
				return true
			}
		}
	}
	return false
}

// Capture the checked scan before starting the survey. A record from another
// commit needs rechecking. A saved portable setup follows the restore path.
func Capture(ctx context.Context, tx *store.Tx, repo, folder string, inv *web.RepositoryInventory) error {
	var design, screens []byte
	if err := tx.QueryRow(ctx, `SELECT
 (SELECT record FROM design_file_revisions WHERE repository_id=$1 ORDER BY revision DESC LIMIT 1),
 (SELECT record FROM mockup_revisions WHERE scope='repository:'||$1 ORDER BY revision DESC LIMIT 1)`, repo).Scan(&design, &screens); err != nil {
		return err
	}
	d := new(link.RecordDesignRequest)
	m := new(link.RecordMocksRequest)
	needDesign := len(inv.Designs) > 0 && !(proto.Unmarshal(design, d) == nil && d.Commit == inv.Head && slices.Contains(inv.Designs, d.File))
	needScreens := visual(inv) && !(proto.Unmarshal(screens, m) == nil && m.Commit == inv.Head && len(m.Screens) > 0)
	_, err := tx.Exec(ctx, `INSERT INTO import_inventory(folder_id,need_design,need_screens) VALUES($1,$2,$3)
 ON CONFLICT(folder_id) DO UPDATE SET source_agent=NULL,interface_choice='',need_design=excluded.need_design,need_screens=excluded.need_screens`, folder, needDesign, needScreens)
	return err
}

type Inventory struct {
	Design, Screens bool
	Choice          string
}

func Read(ctx context.Context, tx *store.Tx, source string) (Inventory, error) {
	var i Inventory
	err := tx.QueryRow(ctx, "SELECT need_design,need_screens,interface_choice FROM import_inventory WHERE source_agent=$1", source).Scan(&i.Design, &i.Screens, &i.Choice)
	if errors.Is(err, pgx.ErrNoRows) {
		return Inventory{}, nil
	}
	return i, err
}

var cleanup = regexp.MustCompile(`(?i)^(?:remove|delete|purge|clean[ -]?up|discard|drop|tidy|prune|erase)\b`)

func Cleanup(text string) bool { return cleanup.MatchString(strings.TrimSpace(text)) }

var designTitle = regexp.MustCompile(`(?i)\b(designs?|figma|openpencil)\b`)
var screensTitle = regexp.MustCompile(`(?i)\b(mock[ -]?ups?|screens?|screenshots?|previews?)\b`)

// Reconcile before the owner sees the question. The same list is stored in
// the request and passed unchanged to Define. Never execute an added task here.
func (i Inventory) Proposal(titles []string) []string {
	design := i.Design && i.Choice != "skip"
	screens := (i.Screens || i.Choice == "include") && i.Choice != "skip"
	var out []string
	if design {
		out = append(out, Design)
	}
	if screens {
		out = append(out, Screens)
	}
	for _, t := range titles {
		if Cleanup(t) {
			continue
		}
		hasDesign, hasScreens := designTitle.MatchString(t), screensTitle.MatchString(t)
		if i.Choice == "skip" && (hasDesign || hasScreens) {
			continue
		}
		if (hasDesign || hasScreens) && (!hasDesign || design) && (!hasScreens || screens) {
			continue
		}
		out = append(out, t)
	}
	return out
}
