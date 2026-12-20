package board

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"google.golang.org/protobuf/proto"
)

type previewKey struct{ target, state, viewport string }

// Read the actual observation ledger, never the evidence text in the verdict.
// An interrupted reviewer can resume the same submission. A fresh submission,
// new scope or changed content needs its own evidence.
func browserGap(ctx context.Context, q querier, project, sprint string, submission int, scope []byte, checks []*acceptance.Check) (string, bool, error) {
	inventory, err := importStageOutput(ctx, q, sprint, "inventory")
	if err != nil {
		return "", false, err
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
		return "", false, nil
	}
	var raw []byte
	var rev int
	if err := q.QueryRow(ctx, "SELECT revision,record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&rev, &raw); err != nil {
		if err == pgx.ErrNoRows {
			return "Record the mockups before verifying the inventory.", false, nil
		}
		return "", false, err
	}
	var m linkv1.RecordMocksRequest
	if err := proto.Unmarshal(raw, &m); err != nil {
		return "", false, err
	}
	// Reuse observations only after comparing the record actually viewed.
	// A page could have changed and changed back during this review.
	revisions := []int{rev}
	if ids := namedScreens(checks, inventory); len(ids) > 0 {
		current, err := screenDigest(raw, ids)
		if err != nil {
			return "", false, err
		}
		old, err := q.Query(ctx, `SELECT revision,record FROM mockup_revisions WHERE scope=$1 AND revision<$2 AND revision IN
 (SELECT revision FROM import_preview_observations WHERE sprint_id=$3 AND submission=$4 AND scope_sha256=$5)
 ORDER BY revision DESC LIMIT 16`, "project:"+project, rev, sprint, submission, scope)
		if err != nil {
			return "", false, err
		}
		defer old.Close()
		for old.Next() {
			var n int
			var previous []byte
			if err := old.Scan(&n, &previous); err != nil {
				return "", false, err
			}
			if digest, err := screenDigest(previous, ids); err == nil && current == digest {
				revisions = append(revisions, n)
			}
		}
		if err := old.Err(); err != nil {
			return "", false, err
		}
	}
	// Only integer revision numbers from the database are interpolated.
	revList := make([]string, len(revisions))
	for i, n := range revisions {
		revList[i] = strconv.Itoa(n)
	}
	rows, err := q.Query(ctx, `SELECT target,state_name,viewport,outcome FROM import_preview_observations
 WHERE sprint_id=$1 AND submission=$2 AND scope_sha256=$3 AND revision IN (`+strings.Join(revList, ",")+`)`, sprint, submission, scope)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	seen := map[previewKey]bool{}
	failed := map[previewKey]bool{}
	needsImage := map[previewKey]bool{}
	interactive := map[previewKey]bool{}
	changed := map[previewKey]bool{}
	for rows.Next() {
		var k previewKey
		var outcome string
		if err := rows.Scan(&k.target, &k.state, &k.viewport, &outcome); err != nil {
			return "", false, err
		}
		outcome = strings.TrimPrefix(outcome, "diagnostic:")
		switch outcome {
		case "runtime-failure":
			return "An exception, blocked request or missing frame content prevented verification of " + k.target + " (" + k.viewport + "). Inspect the running preview.", true, nil
		case "needs-image":
			needsImage[k] = true
		case "strict-console":
			return "The approved clean-console check failed for " + k.target + " (" + k.viewport + "). Review the diagnostic and the agreed scope.", true, nil
		case "failed":
			failed[k] = true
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
		return "", false, err
	}
	var gaps []string
	var repair bool
	check := func(k previewKey, action bool) {
		label := k.target + " (" + k.viewport + ")"
		if k.state != "" {
			label += fmt.Sprintf(" state %q", k.state)
		}
		if !seen[k] && failed[k] {
			repair = true
			gaps = append(gaps, "inspect the browser errors for "+label+" and repair the page before rechecking")
		} else if !seen[k] && needsImage[k] {
			gaps = append(gaps, "request a screenshot and verify the scene for "+label)
		} else if !seen[k] {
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
		return "", false, nil
	}
	return fmt.Sprintf("Missing browser observations for revision %d (%d remaining). Use read_design_record kind preview to %s.", rev, len(gaps), strings.Join(gaps[:min(5, len(gaps))], ", ")), repair, nil
}
