package board

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"google.golang.org/protobuf/proto"
)

// Check the saved records against the agreed deliverables before assembling the candidate.
func validateImportRecords(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) (string, error) {
	var screens map[string]bool
	linked, standalone := acceptance.ComponentChecks(checks)
	for _, c := range checks {
		if file := designTarget(c); file != "" {
			var raw []byte
			err := q.QueryRow(ctx, "SELECT record FROM design_file_revisions WHERE repository_id=(SELECT repository_id FROM projects WHERE id=$1) AND ($2='*' OR design_path=$2) ORDER BY revision DESC LIMIT 1", project, file).Scan(&raw)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return "", err
			}
			var design linkv1.RecordDesignRequest
			if err != nil || proto.Unmarshal(raw, &design) != nil || design.GetFile() == "" || file != "*" && design.GetFile() != file {
				return "Record the design source " + file + ".", nil
			}
		}
		screen, count := acceptance.Tag(c, "screen"), acceptance.Tag(c, "screens")
		if screen == "" && count == "" && acceptance.Tag(c, "components") == "" {
			continue
		}
		if screens == nil {
			var raw []byte
			err := q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return "", err
			}
			var record linkv1.RecordMocksRequest
			if err != nil || proto.Unmarshal(raw, &record) != nil {
				return "Record the approved mockup inventory before completion.", nil
			}
			inventory, err := importStageOutput(ctx, q, sprint, "inventory")
			if err != nil {
				return "", err
			}
			assigned, err := assignedScreens(ctx, q, project, sprint, inventory, checks)
			if err != nil {
				return "", err
			}
			// The teams of the assigned screens can record them after the shared components.
			elsewhere := assigned != nil && len(assigned) == 0 && len(record.Components) > 0
			if len(record.Screens) == 0 && (!standalone || linked) && !elsewhere {
				return "Record the approved mockup inventory before completion.", nil
			}
			share, err := readMockShare(ctx, q, project, sprint, inventory, checks, assigned, &record)
			if err != nil {
				return "", err
			}
			screens = make(map[string]bool, len(record.Screens))
			views := make(map[string]bool)
			for _, s := range record.Screens {
				if s.Id == "" || screens[s.Id] {
					return "Give each recorded screen its own identifier.", nil
				}
				view := fmt.Sprintf("%d/%s", s.Kind, s.Path)
				if views[view] {
					return "Give each screen a distinct page or device layout. Record alternative states on that screen.", nil
				}
				views[view] = true
				screens[s.Id] = true
			}
			if linked || standalone {
				if reason := share.linkGap(&record); reason != "" {
					return reason, nil
				}
			}
			for _, f := range record.Fields {
				if share.coversField(f) && (f.Match == linkv1.FieldMatch_FIELD_MATCH_UNCHECKED || f.Match == linkv1.FieldMatch_FIELD_MATCH_UNSPECIFIED) {
					return "Check every recorded mockup field against the contract.", nil
				}
			}
		}
		if count != "" {
			n, err := strconv.Atoi(count)
			if err != nil || n < 1 || len(screens) < n {
				return "The recorded screens do not cover the agreed inventory.", nil
			}
		}
		if screen != "" && !screens[screen] {
			return "The recorded mockups are missing " + screen + ".", nil
		}
	}
	return "", nil
}

// Keep the shared inventory for registration and count checks. An assignment can omit a screen
// only when another approved sprint explicitly owns the screen.
// An unassigned inventory entry still requires proof here.
func assignedScreens(ctx context.Context, q querier, project, sprint, inventory string, checks []*acceptance.Check) (map[string]bool, error) {
	ids := map[string]bool{}
	combinedInteraction := false
	for _, c := range checks {
		if acceptance.Tag(c, "screens") != "" && requiresClick(c) {
			combinedInteraction = true
		}
		if id := acceptance.Tag(c, "screen"); id != "" {
			ids[id] = true
		}
	}
	extra := inventoryScreens(inventory)
	if len(extra) == 0 && len(ids) == 0 {
		return nil, nil
	}
	// A combined interaction requirement explicitly includes retained
	// screens even when another team also owns them.
	if combinedInteraction {
		for _, id := range extra {
			ids[id] = true
		}
		return ids, nil
	}
	if !slices.ContainsFunc(extra, func(id string) bool { return !ids[id] }) {
		return ids, nil
	}
	rows, err := q.Query(ctx, "SELECT goal FROM sprints WHERE project_id=$1 AND id<>$2", project, sprint)
	if err != nil {
		return nil, err
	}
	goals, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	peers := map[string]bool{}
	for _, goal := range goals {
		for _, c := range acceptance.Checks("peer", goal, "") {
			if id := acceptance.Tag(c, "screen"); id != "" {
				peers[id] = true
			}
		}
	}
	for _, id := range extra {
		if !peers[id] {
			ids[id] = true
		}
	}
	return ids, nil
}

// A mockShare identifies the parts of a shared record covered by one assignment.
type mockShare struct {
	// screens are the assigned screens. They are nil when no inventory names any.
	screens map[string]bool
	// linked are the screens whose links to components this assignment covers.
	linked map[string]bool
	// unlinked tells that a component without any screen is a finding, unless an inventory names it as standalone.
	// It is false while the record still lacks a screen that another sprint names, because the component can belong there.
	unlinked bool
	// demos are the components that need demos in the record.
	demos map[string]bool
	// standalone are the components that the inventories of the whole import name without a screen.
	standalone map[string]bool
	// whole tells that the assignment covers the complete record.
	whole bool
}

// readMockShare divides the record. A sprint with a check for linked components also covers the components
// that its own inventory names, and each component and screen that no other sprint with such a check covers.
func readMockShare(ctx context.Context, q querier, project, sprint, inventory string, checks []*acceptance.Check, screens map[string]bool, m *linkv1.RecordMocksRequest) (mockShare, error) {
	share := mockShare{screens: screens, linked: screens, demos: map[string]bool{}}
	linked, standalone := acceptance.ComponentChecks(checks)
	counted := slices.ContainsFunc(checks, func(c *acceptance.Check) bool { return acceptance.Tag(c, "screens") != "" })
	share.whole = screens == nil && (counted || linked || !standalone)
	var err error
	if share.standalone, err = importscope.StandaloneComponents(ctx, q, project); err != nil {
		return share, err
	}
	if standalone || linked {
		for _, id := range acceptance.InventoryComponents(inventory) {
			share.demos[id] = true
		}
	}
	if linked {
		others, named, err := linkedElsewhere(ctx, q, project, sprint)
		if err != nil {
			return share, err
		}
		share.linked = map[string]bool{}
		for _, screen := range m.Screens {
			share.linked[screen.Id] = screens[screen.Id] || !others[screen.Id]
			delete(named, screen.Id)
		}
		share.unlinked = len(named) == 0
		for _, c := range m.Components {
			if slices.ContainsFunc(c.ScreenIds, func(id string) bool { return share.linked[id] }) {
				share.demos[c.Id] = true
			}
		}
	}
	return share, nil
}

// linkedElsewhere returns the assigned screens of the other sprints that check linked components, and the
// screens that any other sprint names in its requirement.
func linkedElsewhere(ctx context.Context, q querier, project, sprint string) (covered, named map[string]bool, err error) {
	rows, err := q.Query(ctx, "SELECT id,goal FROM sprints WHERE project_id=$1 AND id<>$2", project, sprint)
	if err != nil {
		return nil, nil, err
	}
	type peer struct{ ID, Goal string }
	peers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[peer])
	if err != nil {
		return nil, nil, err
	}
	covered, named = map[string]bool{}, map[string]bool{}
	for _, p := range peers {
		checks := acceptance.Checks("peer", p.Goal, "")
		for _, c := range checks {
			if id := acceptance.Tag(c, "screen"); id != "" {
				named[id] = true
			}
		}
		if linked, _ := acceptance.ComponentChecks(checks); !linked {
			continue
		}
		inventory, err := importStageOutput(ctx, q, p.ID, "inventory")
		if err != nil {
			return nil, nil, err
		}
		screens, err := assignedScreens(ctx, q, project, p.ID, inventory, checks)
		if err != nil {
			return nil, nil, err
		}
		for id := range screens {
			covered[id] = true
		}
	}
	return covered, named, nil
}

// coversField reports whether a field belongs to this assignment. Shared fields belong to every assignment.
func (s mockShare) coversField(f *linkv1.MockFieldRecord) bool {
	return s.whole || len(f.ScreenIds) == 0 || slices.ContainsFunc(f.ScreenIds, func(id string) bool { return s.screens[id] })
}

// linkGap checks the sources and demos of the components in this share, and their links to the screens
// whose links it covers. The other assignments cover the other links.
func (s mockShare) linkGap(record *linkv1.RecordMocksRequest) string {
	m, unlinked := new(linkv1.RecordMocksRequest), maps.Clone(s.standalone)
	for _, screen := range record.Screens {
		if s.linked[screen.Id] {
			m.Screens = append(m.Screens, screen)
		}
	}
	for _, c := range record.Components {
		if !s.demos[c.Id] && (!s.unlinked || len(c.ScreenIds) > 0 || s.standalone[c.Id]) {
			continue
		}
		if len(c.ScreenIds) > 0 || !s.unlinked {
			unlinked[c.Id] = true
		}
		c = proto.CloneOf(c)
		c.ScreenIds = slices.DeleteFunc(c.ScreenIds, func(id string) bool { return !s.linked[id] })
		m.Components = append(m.Components, c)
	}
	// Other assignments can cover the whole record of a team that names no component itself.
	if len(m.Components) == 0 && len(m.Screens) == 0 && len(record.Components) > 0 {
		return ""
	}
	return acceptance.ComponentCoverage(m, true, unlinked)
}

func requiresClick(c *acceptance.Check) bool {
	return strings.Contains(strings.ToLower(c.ExpectedResult), "click")
}
