package board

import (
	"bytes"
	"context"
	"crypto/sha256"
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

type previewKey struct{ target, state, viewport string }

// Keep the shared inventory for registration and count checks. Only skip
// browser work when another approved sprint explicitly owns the screen.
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

// A mockShare is the part of the shared mockup record that the review of one sprint covers. Teams add
// their parts at different times, so an unfinished part of another team is no finding against this one.
type mockShare struct {
	// screens are the assigned screens. They are nil when no inventory names any.
	screens map[string]bool
	// linked are the screens whose links to components the review checks.
	linked map[string]bool
	// unlinked tells that a component without any screen is a finding, unless an inventory names it as standalone.
	// It is false while the record still lacks a screen that another sprint names, because the component can belong there.
	unlinked bool
	// demos are the components whose demo the review opens.
	demos map[string]bool
	// standalone are the components that the inventories of the whole import name without a screen.
	standalone map[string]bool
	// whole tells that nothing limits the review, so it covers the complete record.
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

// coversField reports whether the review checks a field. A field without a screen belongs to every review.
func (s mockShare) coversField(f *linkv1.MockFieldRecord) bool {
	return s.whole || len(f.ScreenIds) == 0 || slices.ContainsFunc(f.ScreenIds, func(id string) bool { return s.screens[id] })
}

// linkGap checks the sources and demos of the components in this share, and their links to the screens
// whose links it covers. The other reviews check the other links.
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
	// Other reviews can cover the whole record of a team that names no component itself.
	if len(m.Components) == 0 && len(m.Screens) == 0 && len(record.Components) > 0 {
		return ""
	}
	return acceptance.ComponentCoverage(m, true, unlinked)
}

func requiresClick(c *acceptance.Check) bool {
	return strings.Contains(strings.ToLower(c.ExpectedResult), "click")
}

// Read the actual observation ledger, never the evidence text in the verdict.
// An interrupted reviewer can resume the same submission. A fresh submission,
// new scope or changed content needs its own evidence.
func browserGap(ctx context.Context, q querier, project, sprint string, submission int, scope []byte, checks []*acceptance.Check) (string, bool, error) {
	r, err := browserCheck(ctx, q, project, sprint, submission, scope, checks)
	return r.gap, r.repair, err
}

// ReviewTarget identifies one registered page of the submitted review.
type ReviewTarget struct {
	Target, State, Viewport, Entry string
	Completed                      bool
}

// Each result records which assigned screens and component demos have all
// the browser observations required by this review.
type browserResult struct {
	targets     []ReviewTarget
	pass        previewPass
	reused      []string
	remaining   []string
	gap         string
	repair      bool
	screens     map[string]bool
	components  map[string]bool
	limitations []string
	// commit holds the previews, once nothing is missing.
	commit string
}

// browserCheck is the server's own check of what a reviewer saw. The progress of an import counts a
// screen as verified only when this check finds nothing missing for it.
func browserCheck(ctx context.Context, q querier, project, sprint string, submission int, scope []byte, checks []*acceptance.Check) (browserResult, error) {
	return reviewObservations(ctx, q, project, sprint, submission, scope, checks, false)
}

// Only a passing verdict needs to collect the raw file manifests. Polling
// progress uses the ledger outcomes and the last accepted proof.
func reviewObservations(ctx context.Context, q querier, project, sprint string, submission int, scope []byte, checks []*acceptance.Check, collect bool) (browserResult, error) {
	none := browserResult{}
	inventory, err := importStageOutput(ctx, q, sprint, "inventory")
	if err != nil {
		return none, err
	}
	screens, err := assignedScreens(ctx, q, project, sprint, inventory, checks)
	if err != nil {
		return none, err
	}
	linked, standalone := acceptance.ComponentChecks(checks)
	var required, clicks bool
	clickTargets := map[string]bool{}
	for _, c := range checks {
		required = required || acceptance.Tag(c, "screens") != ""
		if requiresClick(c) {
			if key := acceptance.Tag(c, "screen"); key != "" {
				clickTargets[key] = true
			} else if acceptance.Tag(c, "screens") != "" {
				clicks = true
			}
		}
	}
	if !standalone && !linked && !required && len(screens) == 0 {
		return none, nil
	}
	var raw []byte
	var rev int
	if err := q.QueryRow(ctx, "SELECT revision,record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&rev, &raw); err != nil {
		if err == pgx.ErrNoRows {
			return browserResult{gap: "Record the mockups before verifying the inventory."}, nil
		}
		return none, err
	}
	var m linkv1.RecordMocksRequest
	if err := proto.Unmarshal(raw, &m); err != nil {
		return none, err
	}
	// A component assignment owns demos independently from the screens
	// retained in the same record. Other assignments never inherit them.
	demos := map[string]bool{}
	assignedDemos := map[string]bool{}
	if standalone {
		for _, id := range acceptance.InventoryComponents(inventory) {
			assignedDemos[id] = true
			demos["demo:"+id] = true
		}
		if screens == nil && !required && !linked {
			// A retained page from a separate assignment needs no new review.
			screens = map[string]bool{}
		}
	}
	if linked {
		share, err := readMockShare(ctx, q, project, sprint, inventory, checks, screens, &m)
		if err != nil {
			return none, err
		}
		for id := range share.demos {
			demos["demo:"+id] = true
		}
	}
	// Reuse observations only after comparing the record actually viewed.
	// A page could have changed and changed back during this review.
	const historyLimit = 16
	priorRecords := 0
	revisions := []int{rev}
	if ids := namedScreens(checks, screens); len(ids) > 0 {
		current, err := screenDigest(raw, ids)
		if err != nil {
			return none, err
		}
		// Bound ordinary history, but never let a peer's registrations
		// push a hard failure out of this review's evidence.
		old, err := q.Query(ctx, `SELECT revision,record FROM mockup_revisions WHERE scope=$1 AND revision<$2 AND (
 revision IN (SELECT DISTINCT revision FROM import_preview_observations WHERE sprint_id=$3 AND submission=$4 AND scope_sha256=$5 AND revision<$2 ORDER BY revision DESC LIMIT $6)
 OR revision IN (SELECT revision FROM import_preview_observations WHERE sprint_id=$3 AND submission=$4 AND scope_sha256=$5 AND outcome IN ('runtime-failure','strict-console')))`, "project:"+project, rev, sprint, submission, scope, historyLimit)
		if err != nil {
			return none, err
		}
		defer old.Close()
		for old.Next() {
			priorRecords++
			var n int
			var previous []byte
			if err := old.Scan(&n, &previous); err != nil {
				return none, err
			}
			if digest, err := screenDigest(previous, ids); err == nil && current == digest {
				revisions = append(revisions, n)
			}
		}
		if err := old.Err(); err != nil {
			return none, err
		}
	}
	// Only integer revision numbers from the database are interpolated.
	revList := make([]string, len(revisions))
	for i, n := range revisions {
		revList[i] = strconv.Itoa(n)
	}
	exclusions, err := importExclusions(ctx, q, project)
	if err != nil {
		return none, err
	}
	pass := previewPass{Version: previewPassVersion, Submission: submission, Revision: rev, Scope: scope, Requirements: previewRequirements(checks, inventory, exclusions, screens, demos)}
	previous, err := previousPreviewPass(ctx, q, sprint, pass)
	if err != nil {
		return none, err
	}
	var reused []string
	observations := map[previewKey]*previewProof{}
	incomplete := map[previewKey]bool{}
	standard := map[previewKey]bool{}
	inputColumn := "NULL"
	if collect {
		inputColumn = "input_files"
	}
	rows, err := q.Query(ctx, `SELECT target,state_name,viewport,outcome,`+inputColumn+`,revision,styled,action_sha256 FROM import_preview_observations
 WHERE sprint_id=$1 AND submission=$2 AND scope_sha256=$3 AND revision IN (`+strings.Join(revList, ",")+`)`, sprint, submission, scope)
	if err != nil {
		return none, err
	}
	defer rows.Close()
	swept := map[previewKey]bool{}
	latestSweep := map[previewKey]int{}
	var fatalGap string
	seen := map[previewKey]bool{}
	failed := map[previewKey]bool{}
	needsImage := map[previewKey]bool{}
	interactive := map[previewKey]bool{}
	navigated := map[previewKey]bool{}
	changed := map[previewKey]bool{}
	blocked := map[previewKey][]string{}
	for rows.Next() {
		var k previewKey
		var outcome string
		var rawInputs, action []byte
		var origin, styled int
		if err := rows.Scan(&k.target, &k.state, &k.viewport, &outcome, &rawInputs, &origin, &styled, &action); err != nil {
			return none, err
		}
		if id, ok := strings.CutPrefix(k.target, "screen:"); ok {
			if screens != nil && !screens[id] {
				continue
			}
		} else if !demos[k.target] {
			continue
		}
		if observations[k] == nil {
			observations[k] = &previewProof{Target: k.target, State: k.state, Viewport: k.viewport, Submission: submission, Revision: origin}
		}
		if styled == 0 {
			standard[k] = true
		}
		wasChanged := observations[k].Changed
		// Older rows reached this query only through a matching screen
		// digest, including the commit and the assigned states.
		if collect && !observations[k].observe(rawInputs, outcome) {
			incomplete[k] = true
		}
		// Theme-specific reads add dependencies but cannot certify the
		// default view or its interactions.
		if styled != 0 {
			observations[k].Changed = wasChanged
		}
		outcome = strings.TrimPrefix(outcome, "diagnostic:")
		if rest, ok := strings.CutPrefix(outcome, "blocked:"); ok {
			numbers, action, _ := strings.Cut(rest, ":")
			blocked[k] = append(blocked[k], strings.Split(numbers, ",")...)
			outcome = action
		}
		if styled == 0 && bytes.Equal(action, SweepAction()) && origin > latestSweep[k] {
			latestSweep[k] = origin
			swept[k] = outcome == "viewed" || outcome == "interactive" || outcome == "changed"
		}
		switch outcome {
		case "runtime-failure":
			fatalGap = "An exception, blocked request or missing frame content prevented verification of " + k.target + " (" + k.viewport + "). Inspect the running preview."
		case "needs-image":
			needsImage[k] = true
		case "strict-console":
			fatalGap = "The approved clean-console check failed for " + k.target + " (" + k.viewport + "). Review the diagnostic and the agreed scope."
		case "failed":
			failed[k] = true
		case "navigated":
			navigated[k] = navigated[k] || styled == 0
			seen[k] = true
		case "changed":
			changed[k] = changed[k] || styled == 0
			seen[k] = true
		case "viewed":
			seen[k] = true
		case "interactive", "unchanged":
			seen[k] = true
			interactive[k] = true
		}
	}
	if err := rows.Err(); err != nil {
		return none, err
	}
	var targets []ReviewTarget
	var gaps []string
	var limitations []string
	check := func(k previewKey, action bool, entry string) {
		label := k.target + " (" + k.viewport + ")"
		if k.state != "" {
			label += fmt.Sprintf(" state %q", k.state)
		}
		// A full history window can omit even the name of a lazily loaded
		// dependency. The current verdict still counts, but cannot be reused.
		if priorRecords < historyLimit {
			proof, matched := previous[k]
			matched = matched && proof.Entry == entry && proof.Files[entry] != ""
			if current := observations[k]; current == nil {
				if matched && (!action || proof.Changed) {
					pass.Items = append(pass.Items, proof)
					reused = append(reused, label)
					return
				}
			} else if standard[k] && !incomplete[k] && current.Files[entry] != "" {
				if !matched || current.inheritReads(proof) {
					current.Entry = entry
					pass.Items = append(pass.Items, *current)
				}
			}
		}
		targets = append(targets, ReviewTarget{k.target, k.state, k.viewport, entry, swept[k]})
		if !seen[k] && failed[k] {
			gaps = append(gaps, "reopen "+label+" without clicks, then exercise only enabled controls")
		} else if !seen[k] && needsImage[k] {
			gaps = append(gaps, "request a screenshot and verify the scene for "+label)
		} else if !swept[k] {
			gaps = append(gaps, "open "+label+" with preview_review")
			// A deliberate manual navigation can demonstrate a click on a
			// page with only links. Never transfer a destination button's
			// result to a source with controls, or to a component demo.
		} else if !changed[k] && (interactive[k] || action && (!navigated[k] || demos[k.target])) {
			gaps = append(gaps, "show a working interaction on "+label)
		} else if numbers := blocked[k]; len(numbers) > 0 {
			slices.Sort(numbers)
			limitations = append(limitations, "Studio blocked frame "+strings.Join(slices.Compact(numbers), ", frame ")+" on "+label+".")
		}
	}
	checked := map[string]bool{}
	for _, page := range m.Screens {
		if screens != nil && !screens[page.Id] {
			continue
		}
		before := len(gaps)
		k := previewKey{"screen:" + page.Id, "", "desktop"}
		if page.Kind == linkv1.ScreenKind_SCREEN_KIND_PHONE {
			k.viewport = "phone"
		}
		check(k, clicks || clickTargets[page.Id], page.Path)
		for _, state := range page.States {
			k.state = state.Name
			check(k, false, state.Path)
		}
		checked[page.Id] = len(gaps) == before
	}
	components := map[string]bool{}
	for _, demo := range m.Components {
		if demos["demo:"+demo.Id] {
			before := len(gaps)
			check(previewKey{"demo:" + demo.Id, "", "desktop"}, assignedDemos[demo.Id], demo.DemoPath)
			components[demo.Id] = len(gaps) == before
		}
	}
	if fatalGap != "" {
		return browserResult{gap: fatalGap, repair: true, targets: targets}, nil
	}
	if len(gaps) == 0 {
		return browserResult{targets: targets, reused: reused, pass: pass, screens: checked, components: components, limitations: limitations, commit: m.Commit}, nil
	}
	return browserResult{targets: targets, remaining: gaps, reused: reused, pass: pass, screens: checked, components: components, gap: fmt.Sprintf("Missing browser observations for revision %d (%d remaining). Use read_design_record kind preview_review for the sweep and kind preview for additional interactions. Next, %s.", rev, len(gaps), strings.Join(gaps[:min(5, len(gaps))], ", "))}, nil
}

// SweepAction distinguishes scripted checks from all manual actions, which
// are hashes of JSON arrays of clicks or style options.
func SweepAction() []byte {
	sum := sha256.Sum256([]byte("preview_review/v1"))
	return sum[:]
}

// ReviewTargets binds the browser to the submission the reviewer was given.
// A new registration with a different assignment requires a fresh review.
func ReviewTargets(ctx context.Context, q querier, project, worker string, revision uint32) ([]ReviewTarget, string, int64, error) {
	var sprint, goal string
	var scope []byte
	var turn int64
	var submission int
	err := q.QueryRow(ctx, `SELECT s.id,s.goal,r.submission,r.scope_sha256,a.active_turn FROM import_reviews r
 JOIN sprints s ON s.id=r.sprint_id JOIN projects p ON p.id=s.project_id
 JOIN agents a ON a.id=r.worker_id AND a.project_id=p.id AND a.started_by_agent_id=p.lead_agent_id
 WHERE a.id=$1 AND a.role='reviewer' AND a.state='working' AND a.active_turn IS NOT NULL
 AND s.phase_id='verify' AND p.id=$2 AND p.import_request_id IS NOT NULL AND NOT p.deleted AND NOT p.archived
 AND r.submission=(SELECT max(number) FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='collect')`, worker, project).Scan(&sprint, &goal, &submission, &scope, &turn)
	if err != nil {
		return nil, "", 0, err
	}
	checks := acceptance.Checks("sprint/"+sprint, goal, "")
	exclusions, err := importExclusions(ctx, q, project)
	if err != nil {
		return nil, "", 0, err
	}
	current, err := importSnapshot(ctx, q, project, sprint, checks, exclusions)
	if err != nil {
		return nil, "", 0, err
	}
	if !bytes.Equal(scope, current[:]) {
		return nil, "", 0, pgx.ErrNoRows
	}
	result, err := browserCheck(ctx, q, project, sprint, submission, scope, checks)
	if err != nil {
		return nil, "", 0, err
	}
	// A failure may revoke previously reusable pages. Bind cursors to the
	// ordered targets as well as the exact submitted record.
	h := sha256.New()
	fmt.Fprintf(h, "%s/%s/%d/%x/%d", worker, sprint, submission, scope, revision)
	for _, page := range result.targets {
		fmt.Fprintf(h, "%q/%q/%q/%q", page.Target, page.State, page.Viewport, page.Entry)
	}
	token := h.Sum(nil)
	return result.targets, fmt.Sprintf("%x", token[:16]), turn, nil
}
