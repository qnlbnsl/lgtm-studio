package board

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"google.golang.org/protobuf/proto"
)

type previewKey struct{ target, state, viewport string }

// Read the actual observation ledger, never the evidence text in the verdict.
// An interrupted reviewer can resume the same submission. A fresh submission,
// new scope or new saved revision needs its own evidence.
func browserGap(ctx context.Context, q querier, project, sprint string, submission int, scope []byte, checks []*acceptance.Check) (string, error) {
	inventory, err := importStageOutput(ctx, q, sprint, "inventory")
	if err != nil {
		return "", err
	}
	screens := map[string]bool{}
	for _, key := range inventoryScreens(inventory) {
		screens[key] = true
	}
	var linked, required, clicks bool
	clickTargets := map[string]bool{}
	for _, c := range checks {
		if key := acceptance.Tag(c, "screen"); key != "" {
			screens[key] = true
		}
		linked = linked || acceptance.Tag(c, "components") != ""
		required = required || acceptance.Tag(c, "screens") != ""
		text := strings.ToLower(c.ExpectedResult)
		if strings.Contains(text, "click") {
			if key := acceptance.Tag(c, "screen"); key != "" {
				clickTargets[key] = true
			} else if acceptance.Tag(c, "screens") != "" {
				clicks = true
			}
		}
	}
	if !linked && !required && len(screens) == 0 {
		return "", nil
	}
	var raw []byte
	var rev int
	if err := q.QueryRow(ctx, "SELECT revision,record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&rev, &raw); err != nil {
		if err == pgx.ErrNoRows {
			return "Record the mockups before verifying the inventory.", nil
		}
		return "", err
	}
	var m linkv1.RecordMocksRequest
	if err := proto.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	rows, err := q.Query(ctx, `SELECT target,state_name,viewport,outcome FROM import_preview_observations
 WHERE sprint_id=$1 AND submission=$2 AND scope_sha256=$3 AND revision=$4`, sprint, submission, scope, rev)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	seen := map[previewKey]bool{}
	interactive := map[previewKey]bool{}
	changed := map[previewKey]bool{}
	for rows.Next() {
		var k previewKey
		var outcome string
		if err := rows.Scan(&k.target, &k.state, &k.viewport, &outcome); err != nil {
			return "", err
		}
		switch outcome {
		case "changed":
			changed[k] = true
			seen[k] = true
		case "viewed":
			seen[k] = true
		case "interactive", "unchanged":
			seen[k] = true
			interactive[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	var gaps []string
	check := func(k previewKey, action bool) {
		label := k.target + " (" + k.viewport + ")"
		if k.state != "" {
			label += fmt.Sprintf(" state %q", k.state)
		}
		if !seen[k] {
			gaps = append(gaps, "open "+label)
		} else if (action || interactive[k]) && !changed[k] {
			gaps = append(gaps, "show a working interaction on "+label)
		}
	}
	for _, page := range m.Screens {
		if len(screens) > 0 && !screens[page.Id] {
			continue
		}
		k := previewKey{"screen:" + page.Id, "", "desktop"}
		if page.Kind == linkv1.ScreenKind_SCREEN_KIND_PHONE {
			k.viewport = "phone"
		}
		check(k, clicks || clickTargets[page.Id])
		for _, state := range page.States {
			k.state = state.Name
			check(k, false)
		}
	}
	if linked {
		for _, demo := range m.Components {
			applies := len(screens) == 0
			for _, id := range demo.ScreenIds {
				applies = applies || screens[id]
			}
			if applies {
				check(previewKey{"demo:" + demo.Id, "", "desktop"}, false)
			}
		}
	}
	if len(gaps) == 0 {
		return "", nil
	}
	return fmt.Sprintf("Missing browser observations for revision %d (%d remaining). Use read_design_record kind preview to %s.", rev, len(gaps), strings.Join(gaps[:min(5, len(gaps))], ", ")), nil
}
