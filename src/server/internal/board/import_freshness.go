package board

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
)

// A declaredState is one state of a component or route that a review covers.
type declaredState struct {
	key                                                       string
	cell, source, name, route, state, commit, screens, agreed string
	unmapped                                                  bool
}

// The candidate review covers the current declarations across all teams.
func interfaceStates(ctx context.Context, q querier, project string) ([]declaredState, error) {
	var states []declaredState
	extras, err := capturedInterface(ctx, q, project)
	if err != nil || extras == nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT i.item_key,i.cell,i.source_path,i.component_name,i.route,i.state,i.source_commit,i.screen_ids,i.agreed_states
 FROM ui_items i JOIN projects p ON p.id=i.inventory_project AND p.repository_id=i.repository_id
 WHERE p.id=$1
 ORDER BY i.cell,i.source_path,i.component_name,i.route,i.state`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s declaredState
		if err := rows.Scan(&s.key, &s.cell, &s.source, &s.name, &s.route, &s.state, &s.commit, &s.screens, &s.agreed); err != nil {
			return nil, err
		}
		s.unmapped = s.cell == "" || s.source != "" && progressComponent(extras, webv1.ImportPart_IMPORT_PART_INTERFACE, path.Dir(s.source)) != s.cell
		if s.unmapped || importInterfaceOwner(extras, s.cell) {
			states = append(states, s)
		}
	}
	return states, rows.Err()
}

// interfaceText gives the same declaration to the reviewer. Every path, source and commit stands
// once, and no state is left out.
func interfaceText(states []declaredState) string {
	states = slices.Clone(states)
	slices.SortStableFunc(states, func(a, b declaredState) int {
		if a.unmapped != b.unmapped {
			if a.unmapped {
				return 1
			}
			return -1
		}
		return cmp.Or(strings.Compare(a.cell, b.cell), strings.Compare(a.commit, b.commit))
	})
	var out strings.Builder
	var last declaredState
	for i, s := range states {
		group := i == 0 || s.unmapped != last.unmapped || s.cell != last.cell || s.commit != last.commit
		if group {
			at := "commit " + s.commit
			if s.commit == "" {
				at = "no commit, because the source changed and no evidence counts"
			}
			kind := "Interface path"
			if s.unmapped {
				kind = "Unmapped, does not count toward Now, report separately to the Import lead: path"
			}
			if i > 0 {
				out.WriteString("\n")
			}
			fmt.Fprintf(&out, "%s %q at %s:", kind, s.cell, at)
		}
		if group || s.source != last.source {
			fmt.Fprintf(&out, "\n source %q", s.source)
		}
		if group || s.source != last.source || s.name != last.name || s.route != last.route {
			if s.route != "" {
				fmt.Fprintf(&out, "\n  route %q", s.route)
			} else {
				fmt.Fprintf(&out, "\n  component %q", s.name)
			}
			if s.screens != "" {
				out.WriteString(" shows " + s.screens)
			}
			out.WriteString(": ")
		} else {
			out.WriteString(", ")
		}
		fmt.Fprintf(&out, "%q", s.state)
		if s.agreed != "" {
			out.WriteString(" (agreed " + s.agreed + ")")
		}
		last = s
	}
	return out.String()
}

// Check the entire agreed inventory again, including work with no board tasks.
func staleImport(ctx context.Context, q querier, project string) (string, string, error) {
	items, err := readStatements(ctx, q, project)
	if err != nil {
		return "", "", err
	}
	if _, err = importItems(items); err != nil {
		return "", "", err
	}
	rows, err := q.Query(ctx, "SELECT id,number,goal,phase_id FROM sprints WHERE project_id=$1 ORDER BY number", project)
	if err != nil {
		return "", "", err
	}
	type result struct {
		ID          string
		Number      int
		Goal, Phase string
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[result])
	if err != nil {
		return "", "", err
	}
	for _, r := range all {
		item, found := items[r.Number]
		if !found || item.Pending || item.Exclusion || item.Dropped || item.Removed || item.Text != r.Goal {
			return "", "The import differs from the agreed requirements. Restore the agreed scope in Define.", nil
		}
		delete(items, r.Number)
		checks := acceptance.Checks("sprint/"+r.ID, r.Goal, "")
		if r.Phase != "done" {
			return r.ID, "Wait for the team to submit its work.", nil
		}
		if reason, err := inventoryGap(ctx, q, project, r.ID, checks); reason != "" || err != nil {
			return r.ID, reason, err
		}
		if reason, err := validateImportRecords(ctx, q, project, r.ID, checks); reason != "" || err != nil {
			return r.ID, reason, err
		}
	}
	for _, item := range items {
		if !item.Pending && !item.Exclusion && !item.Dropped && !item.Removed {
			return "", "Assign all approved requirements before delivery.", nil
		}
	}
	if len(all) == 0 {
		return "", "An import needs at least one submitted deliverable.", nil
	}
	if problem, err := uiDeliveryGap(ctx, q, project); problem != "" || err != nil {
		if err != nil {
			return "", "", err
		}
		// Return the affected assignment when the missing evidence belongs to a team.
		for _, r := range slices.Backward(all) {
			gap, err := sprintInterfaceGap(ctx, q, project, r.ID, r.Number, acceptance.Checks("sprint/"+r.ID, r.Goal, ""))
			if gap != "" || err != nil {
				return r.ID, gap, err
			}
		}
		return "", problem, nil
	}
	return "", "", nil
}
