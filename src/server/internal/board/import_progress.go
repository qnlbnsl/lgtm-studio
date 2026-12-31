package board

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The option of the coverage question that leaves the interface out of the import. See requests/import_choice.go.
const skipInterfaceOption = 3

// GetImportProgress counts what an import project has recorded and verified, from the records that the
// server already keeps. Selected interface cells use the captured states and their three checks.
func (s *Service) GetImportProgress(ctx context.Context, req *connect.Request[webv1.GetImportProgressRequest]) (*connect.Response[webv1.GetImportProgressResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, errSignIn
	}
	project := req.Msg.GetProjectId()
	if !validID(project) {
		return nil, errInvalidID
	}
	response := &webv1.GetImportProgressResponse{}
	err := s.board.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := importProgress(ctx, tx, project, response); err != nil {
			return err
		}
		if err := importReviewProgress(ctx, tx, project, response); err != nil {
			return err
		}
		if s.board.DrawingProgress != nil {
			drawing, err := s.board.DrawingProgress(ctx, tx, project)
			if err != nil {
				return err
			}
			response.Drawing = drawing
		}
		return nil
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(response), nil
}

func importProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	extras, err := projects.ImportExtras(ctx, q, project)
	if err != nil {
		return err
	}
	return importProgressFor(ctx, q, project, extras, out, false)
}

// A finish or resume already holds the project and its saved choices. It is final: a check counts only for
// the registered drawing. The progress that a person sees counts every check that is valid now.
func importProgressFor(ctx context.Context, q querier, project string, extras *webv1.ImportExtras, out *webv1.GetImportProgressResponse, final bool) error {
	left, err := importLeftOut(ctx, q, project, extras)
	if err != nil {
		return err
	}
	out.LeftOut = left
	selected := slices.ContainsFunc(extras.GetCells(), func(c *webv1.ImportExtraChoice) bool {
		return c.Timing == webv1.ImportExtraChoice_TIMING_NOW && c.Part == webv1.ImportPart_IMPORT_PART_INTERFACE
	})
	// Skipping the environment defers every selected interface cell, including
	// drawings that a previous import already saved in the repository.
	selected = (extras == nil || selected) && !slices.ContainsFunc(left, func(x *webv1.ImportLeftOut) bool { return x.Kind == "interface" })
	if selected && extras != nil {
		file, _, digest, err := registeredUIDrawing(ctx, q, project)
		if err != nil {
			return err
		}
		if err := uiMeasures(ctx, q, project, extras, out, file, digest, final); err != nil {
			return err
		}
		assigned, err := drawingAssignments(ctx, q, project, out)
		if err != nil {
			return err
		}
		if err := builtInterface(ctx, q, project, extras, assigned, out); err != nil {
			return err
		}
	} else if selected {
		if err := screenMeasures(ctx, q, project, extras, out); err != nil {
			return err
		}
	}
	return importTests(ctx, q, project, extras, out)
}

// Drawing states count once across teams. A guide or registration-only
// assignment still needs its own board row, even if its title names a screen.
func drawingAssignments(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) ([]assignedInterface, error) {
	rows, err := q.Query(ctx, `SELECT s.id,s.goal,
 coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),'')
 FROM sprints s WHERE s.project_id=$1 ORDER BY s.number`, project)
	if err != nil {
		return nil, err
	}
	type assignment struct{ ID, Goal, Inventory string }
	sprints, err := pgx.CollectRows(rows, pgx.RowToStructByPos[assignment])
	if err != nil {
		return nil, err
	}
	empty := true
	var assigned []assignedInterface
	for _, sp := range sprints {
		checks := acceptance.Checks("sprint/"+sp.ID, sp.Goal, "")
		selected, known := screenInventory(checks, sp.Inventory)
		_, standalone := acceptance.ComponentChecks(checks)
		if standalone && len(acceptance.InventoryComponents(sp.Inventory)) == 0 {
			out.Parts = append(out.Parts, pendingComponents(sp.ID, false))
			clearTotals(out.ComponentsRecorded, out.ComponentsVerified)
		}
		var components []string
		if standalone {
			components = acceptance.InventoryComponents(sp.Inventory)
		}
		if !selected {
			if len(components) > 0 {
				assigned = append(assigned, assignedInterface{sprint: sp.ID, components: components})
			}
			continue
		}
		if !known {
			out.Parts = append(out.Parts, pendingScreens(sp.ID, checks, false))
			clearTotals(out.ScreensRecorded, out.ScreensVerified)
			empty = false
			continue
		}
		ids, err := assignedScreens(ctx, q, project, sp.ID, sp.Inventory, checks)
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			empty = false
		}
		if len(ids) > 0 || len(components) > 0 {
			assigned = append(assigned, assignedInterface{sprint: sp.ID, screens: ids, components: components})
		} else if !standalone {
			out.EmptyScreenSprintIds = append(out.EmptyScreenSprintIds, sp.ID)
		}
	}
	if empty && len(out.EmptyScreenSprintIds) > 0 && out.ScreensRecorded.Total == 0 {
		out.ScreensRecorded.TotalKnown = true
		out.ScreensVerified.TotalKnown = true
	}
	return assigned, nil
}

// The drawing can already contain verified items from another assignment.
// Keep those counts, but wait for every inventory before reporting a total.
func clearTotals(measures ...*webv1.ImportMeasure) {
	for _, m := range measures {
		m.Total, m.TotalKnown = 0, false
	}
}

func pendingScreens(sprint string, checks []*acceptance.Check, stale bool) *webv1.ImportProgressPart {
	return &webv1.ImportProgressPart{SprintId: sprint, Capability: webv1.ImportPart_IMPORT_PART_INTERFACE, AgreedScreens: screenTarget(checks),
		InventoryPending: true, AcceptanceStale: stale, ScreensRecorded: measure(0, 0, false), ScreensVerified: measure(0, 0, false)}
}

// screenTarget returns the number of screens that a deliverable names. The text that Studio proposes says
// one screen until the lead replaces it, so one is no number yet. A named screen counts itself.
func screenTarget(checks []*acceptance.Check) uint32 {
	var total, named uint32
	for _, c := range checks {
		if n, err := strconv.ParseUint(acceptance.Tag(c, "screens"), 10, 16); err == nil {
			total += uint32(n)
		}
		if acceptance.Tag(c, "screen") != "" {
			named++
		}
	}
	if total == 1 {
		total = 0
	}
	return max(total, named)
}

func measure(count, total int, known bool) *webv1.ImportMeasure {
	m := &webv1.ImportMeasure{Count: uint32(count), TotalKnown: known}
	if known {
		m.Total = uint32(total)
	}
	return m
}

// A named target is useful even before inventory, but only an inventory answer
// closes the denominator. An explicit "none" is different from an absent line.
func screenInventory(checks []*acceptance.Check, text string) (selected, complete bool) {
	linked, standalone := acceptance.ComponentChecks(checks)
	for _, c := range checks {
		if acceptance.Tag(c, "screens") != "" || acceptance.Tag(c, "screen") != "" || linked {
			selected = true
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		if list, ok := strings.CutPrefix(strings.TrimSpace(line), "Screens:"); ok && strings.TrimSpace(list) != "" {
			if standalone && !selected && emptyScreenInventory.MatchString(strings.TrimSpace(list)) {
				continue
			}
			return true, true
		}
	}
	return selected, false
}

// Match repository paths on directory boundaries. A nested unchecked component
// still owns its files. Its parent must not receive credit for them.
func progressComponent(extras *webv1.ImportExtras, kind webv1.ImportPart, dir string) string {
	var owner string
	for _, cell := range extras.GetCells() {
		if cell.Part != kind {
			continue
		}
		key := cell.Component
		if (dir == key || strings.HasPrefix(dir, key+"/") || (key == "Root" && dir == ".")) && len(key) > len(owner) {
			owner = key
		}
	}
	return owner
}

// Only a mapped Now cell counts toward a saved grid. Without a grid,
// screenMeasures reports the assignment inventory independently of Extras.
func importInterfaceOwner(extras *webv1.ImportExtras, owner string) bool {
	if extras == nil {
		return true
	}
	if owner == "" {
		return false
	}
	return slices.ContainsFunc(extras.Cells, func(c *webv1.ImportExtraChoice) bool {
		return c.Part == webv1.ImportPart_IMPORT_PART_INTERFACE && c.Component == owner && c.Timing == webv1.ImportExtraChoice_TIMING_NOW
	})
}

// Before inventory, and for projects without an Extras grid, use source
// directories only. The sample page is a fallback when no source is linked.
func screenOwners(extras *webv1.ImportExtras, dirs, assigned []string) (string, []string) {
	filter := func(owners []string) []string {
		return slices.DeleteFunc(owners, func(owner string) bool { return !importInterfaceOwner(extras, owner) })
	}
	if len(assigned) > 0 {
		return "", filter(slices.Clone(assigned))
	}
	const kind = webv1.ImportPart_IMPORT_PART_INTERFACE
	if len(dirs) == 1 {
		return dirs[0], filter([]string{progressComponent(extras, kind, dirs[0])})
	}
	var owners []string
	for _, dir := range dirs {
		owner := progressComponent(extras, kind, dir)
		if owner != "" && !slices.Contains(owners, owner) {
			owners = append(owners, owner)
		}
	}
	if len(owners) == 0 {
		return "", filter([]string{""})
	}
	return "", filter(owners)
}

func screenMeasures(ctx context.Context, q querier, project string, extras *webv1.ImportExtras, out *webv1.GetImportProgressResponse) error {
	// ApplyImportReview accepts only the latest collect output. Once it deletes
	// the reviewer binding, that output and accepted_sha256 identify the pass.
	rows, err := q.Query(ctx, `SELECT s.id,s.goal,s.phase_id,
 coalesce((SELECT text FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='inventory' AND NOT by_owner ORDER BY number DESC LIMIT 1),''),
 coalesce((SELECT max(number) FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='collect'),0),
 CASE WHEN s.phase_id='done' THEN s.accepted_sha256
 WHEN s.phase_id='verify' AND r.submission=(SELECT max(number) FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='collect') THEN r.scope_sha256 END
 FROM sprints s LEFT JOIN import_reviews r ON r.sprint_id=s.id WHERE s.project_id=$1 ORDER BY s.number`, project)
	if err != nil {
		return err
	}
	type assignment struct {
		id, goal, phase, inventory string
		submission                 int
		scope                      []byte
	}
	sprints, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (assignment, error) {
		var a assignment
		return a, row.Scan(&a.id, &a.goal, &a.phase, &a.inventory, &a.submission, &a.scope)
	})
	if err != nil {
		return err
	}
	var raw []byte
	err = q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var record linkv1.RecordMocksRequest
	if err == nil && proto.Unmarshal(raw, &record) != nil {
		record.Reset()
	}
	sources := map[string][]string{}
	componentSources := map[string]string{}
	for _, component := range record.Components {
		if component.SourcePath == "" {
			continue
		}
		dir := path.Dir(component.SourcePath)
		if component.DemoPath != "" && component.DemoPath != component.SourcePath {
			componentSources[component.Id] = dir
		}
		for _, id := range component.ScreenIds {
			if !slices.Contains(sources[id], dir) {
				sources[id] = append(sources[id], dir)
			}
		}
	}
	recorded := map[string][]string{}
	for _, page := range record.Screens {
		dirs := sources[page.Id]
		if len(dirs) == 0 && page.Path != "" {
			dirs = []string{path.Dir(page.Path)}
		}
		recorded[page.Id] = dirs
	}
	deferred := slices.ContainsFunc(out.LeftOut, func(x *webv1.ImportLeftOut) bool { return x.Kind == "interface" })
	inventory, saved, missing := map[string]bool{}, map[string]bool{}, map[string]bool{}
	complete, hasScreens := true, false
	components := newComponentProgress()
	var exclusions string
	var readExclusions bool
	for _, sp := range sprints {
		checks := acceptance.Checks("sprint/"+sp.id, sp.goal, "")
		selected, known := screenInventory(checks, sp.inventory)
		_, standalone := acceptance.ComponentChecks(checks)
		if !selected && !standalone {
			continue
		}
		ids, err := assignedScreens(ctx, q, project, sp.id, sp.inventory, checks)
		if err != nil {
			return err
		}
		// An explicit "Screens: none" on the guide or a static substitute
		// does not create a runtime assignment after Skip previews.
		if deferred && !standalone && len(ids) == 0 {
			if targeted, _ := screenInventory(checks, ""); !targeted {
				continue
			}
		}
		if selected {
			hasScreens = true
			complete = complete && known
			// A guide or registration-only review has its own board status.
			// A standalone demo can still need verification in the same sprint.
			if known && len(ids) == 0 && !standalone {
				out.EmptyScreenSprintIds = append(out.EmptyScreenSprintIds, sp.id)
				continue
			}
		}
		var passed, demos map[string]bool
		// An incomplete verdict or hold releases the worker but keeps the
		// submission. Only observations keyed to today's scope can be reused.
		retained := false
		if sp.phase == "verify" && sp.submission > 0 && len(sp.scope) == 0 {
			history, err := verificationHistory(ctx, q, sp.id, sp.submission)
			if err != nil {
				return err
			}
			retained = len(history) > 0 && strings.HasPrefix(history[0], IncompleteReview)
		}
		stale := sp.phase == "done"
		if (retained || len(sp.scope) > 0) && sp.submission > 0 {
			if !readExclusions {
				exclusions, err = importExclusions(ctx, q, project)
				if err != nil {
					return err
				}
				readExclusions = true
			}
			current, err := importSnapshot(ctx, q, project, sp.id, checks, exclusions)
			if err != nil {
				return err
			}
			if retained || bytes.Equal(current[:], sp.scope) {
				result, err := browserCheck(ctx, q, project, sp.id, sp.submission, current[:], checks)
				if err != nil {
					return err
				}
				if !result.repair {
					passed, demos = result.screens, result.components
					stale = stale && result.gap != ""
				}
			}
		}
		if standalone {
			components.add(out, extras, sp.id, acceptance.InventoryComponents(sp.inventory), componentSources, demos, stale)
		}
		if !selected {
			continue
		}
		const kind = webv1.ImportPart_IMPORT_PART_INTERFACE
		if !known && len(ids) == 0 {
			out.Parts = append(out.Parts, pendingScreens(sp.id, checks, stale))
		}
		paths, err := inventoryScreenPaths(sp.inventory)
		if err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			dirs, ok := recorded[id]
			dir, owners := screenOwners(extras, dirs, paths[id])
			if len(owners) == 0 {
				continue
			}
			inventory[id] = true
			if ok {
				saved[id] = true
			}
			// All assignments must pass. Count once before expanding the
			// screen into the selected paths that share this assignment.
			if !ok || !passed[id] {
				missing[id] = true
			}
			for _, owner := range owners {
				part := &webv1.ImportProgressPart{SprintId: sp.id, ScreenId: id, Directory: dir, Capability: kind, Component: owner, AcceptanceStale: stale || (sp.phase == "done" && (!ok || !passed[id])),
					ScreensRecorded: measure(0, 1, known), ScreensVerified: measure(0, 1, known)}
				if ok {
					part.ScreensRecorded.Count = 1
					if passed[id] {
						part.ScreensVerified.Count = 1
					}
				}
				out.Parts = append(out.Parts, part)
			}
		}
	}
	components.totals(out)
	if components.selected && !hasScreens {
		return nil
	}
	known := complete && hasScreens
	out.ScreensRecorded = measure(len(saved), len(inventory), known)
	out.ScreensVerified = measure(len(inventory)-len(missing), len(inventory), known)
	return nil
}

// importLeftOut reads what the owner's answers left out of the import: the products that the owner
// unchecked, test settings kept to discovery, and an interface that the owner skipped. It reads the
// durable request records, so it still answers after the request feed has dropped the closed requests.
func importLeftOut(ctx context.Context, q querier, project string, extras *webv1.ImportExtras) ([]*webv1.ImportLeftOut, error) {
	var left []*webv1.ImportLeftOut
	rows, err := q.Query(ctx, `SELECT c.kind,r.body,r.answer FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND c.kind IN ('products','coverage') AND NOT r.open AND r.outcome=$2 AND r.answer IS NOT NULL ORDER BY c.kind`,
		project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	if err != nil {
		return nil, err
	}
	type choice struct {
		kind         string
		body, answer []byte
	}
	choices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (choice, error) {
		var c choice
		return c, row.Scan(&c.kind, &c.body, &c.answer)
	})
	if err != nil {
		return nil, err
	}
	for _, c := range choices {
		var question linkv1.QuestionAsked
		var answer webv1.RequestAnswer
		if proto.Unmarshal(c.body, &question) != nil || proto.Unmarshal(c.answer, &answer) != nil || len(question.Questions) == 0 {
			continue
		}
		options := question.Questions[0].Options
		var picked []uint32
		if given := answer.GetAnswers().GetAnswers(); len(given) > 0 {
			picked = given[0].Options
		}
		switch c.kind {
		case "products":
			for i, option := range options {
				if !slices.Contains(picked, uint32(i)) {
					left = append(left, &webv1.ImportLeftOut{Kind: "product", Label: option.Label})
				}
			}
		case "coverage":
			if extras == nil && slices.Contains(picked, skipInterfaceOption) && len(options) > skipInterfaceOption {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: "interface", Answer: options[skipInterfaceOption].Label})
			}
		}
	}
	var testing, setup string
	err = q.QueryRow(ctx, "SELECT testing,setup_policy FROM import_options WHERE project_id=$1", project).Scan(&testing, &setup)
	if errors.Is(err, pgx.ErrNoRows) {
		return left, nil
	}
	if err != nil {
		return nil, err
	}
	// Finish supersedes the earlier coverage and testing answers. The durable
	// environment decision comes later and applies to every selected preview.
	if setup == "skip" {
		for _, cell := range extras.GetCells() {
			if cell.Timing == webv1.ImportExtraChoice_TIMING_NOW && cell.Part == webv1.ImportPart_IMPORT_PART_INTERFACE {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: cell.Component, Answer: "Skip previews"})
			}
		}
	}
	if extras == nil && testing == "discover" {
		left = append(left, &webv1.ImportLeftOut{Kind: "tests", Label: "tests", Answer: "Discover only"})
	}
	return left, nil
}

// The active review binding is consumed at verdict time. The assignment
// survives it. Select one reviewer per sprint even when policy required
// a fresh session, and never treat that history as a live binding.
func importReviewProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	var phase, problem string
	var status int32
	var ending bool
	err := q.QueryRow(ctx, `SELECT p.import_status,p.import_end_requested,coalesce(ps.phase_id,''),coalesce(ps.delivery_problem,'')
 FROM projects p LEFT JOIN project_stages ps ON ps.project_id=p.id WHERE p.id=$1`, project).Scan(&status, &ending, &phase, &problem)
	if err != nil {
		return err
	}
	switch {
	case webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_COMPLETE:
		out.Delivery = "done"
	case ending || webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_PARTIAL || webv1.ImportStatus(status) == webv1.ImportStatus_IMPORT_STATUS_NEEDS_REFRESH:
		out.Delivery = "blocked"
	case phase == "delivery" && problem != "":
		out.Delivery = "blocked"
	case phase == "publishing" || phase == "handover":
		out.Delivery = "running"
	default:
		out.Delivery = "queued"
	}
	stale := map[string]bool{}
	for _, part := range out.Parts {
		if part.AcceptanceStale {
			stale[part.SprintId] = true
		}
	}
	items, err := ImportDeliverables(ctx, q, project)
	if err != nil {
		return err
	}
	rows, err := q.Query(ctx, `SELECT s.id,s.number,s.name,
 coalesce((SELECT t.id FROM teams t WHERE t.project_id=s.project_id AND NOT t.deleted AND s.id=ANY(t.sprint_ids) LIMIT 1),''),
 coalesce(r.worker_id,(SELECT a.id FROM agents a WHERE a.project_id=s.project_id AND a.role='reviewer'
 AND a.assignment_sprint_id=s.id ORDER BY a.created_at DESC,a.id DESC LIMIT 1),''),
 CASE WHEN s.phase_id='done' AND s.accepted_sha256 IS NOT NULL THEN 'done'
 WHEN s.phase_id IN ('paused','blocked') THEN 'blocked'
 WHEN s.phase_id='verify' AND (coalesce(w.waiting,0)>0 OR coalesce(r.browser_blocked,0)>0) THEN 'blocked'
 WHEN s.phase_id='verify' AND active.state IN ('working','starting','idle') THEN 'running'
 WHEN s.phase_id='verify' AND (SELECT o.text FROM sprint_outputs o WHERE o.sprint_id=s.id ORDER BY o.number DESC LIMIT 1) LIKE $2 THEN 'blocked'
 ELSE 'queued' END
 FROM sprints s LEFT JOIN import_reviews r ON r.sprint_id=s.id
 LEFT JOIN agents active ON active.id=r.worker_id
 LEFT JOIN import_browser_waits w ON w.sprint_id=s.id AND w.submission=(SELECT max(n.number) FROM sprint_outputs n WHERE n.sprint_id=s.id AND n.phase_id='collect')
 WHERE s.project_id=$1 ORDER BY s.number`, project, verificationHold+"%")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		review := new(webv1.ImportReviewProgress)
		if err := rows.Scan(&review.SprintId, &review.Number, &review.Title, &review.TeamId, &review.ReviewerId, &review.State); err != nil {
			return err
		}
		if item := items[review.Number]; item != nil {
			review.Title = item.Title
		}
		if stale[review.SprintId] && review.State == "done" {
			review.State = "queued"
		}
		out.Reviews = append(out.Reviews, review)
	}
	return rows.Err()
}
