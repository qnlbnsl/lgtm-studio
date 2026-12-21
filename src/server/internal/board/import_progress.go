package board

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path"
	"slices"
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
// server already keeps. A screen counts as verified only when the browser check of its review finds
// nothing missing, never from the raw observation rows.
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
		return importProgress(ctx, tx, project, response)
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(response), nil
}

func importProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	left, err := importLeftOut(ctx, q, project)
	if err != nil {
		return err
	}
	extras, err := projects.ImportExtras(ctx, q, project)
	if err != nil {
		return err
	}
	if extras != nil {
		left = slices.DeleteFunc(left, func(x *webv1.ImportLeftOut) bool { return x.Kind != "product" })
	}
	out.LeftOut = left
	if (extras == nil || slices.ContainsFunc(extras.Cells, func(c *webv1.ImportExtraChoice) bool {
		return c.Selected && c.Part == webv1.ImportPart_IMPORT_PART_INTERFACE
	})) && !slices.ContainsFunc(left, func(x *webv1.ImportLeftOut) bool { return x.Kind == "interface" }) {
		if err := screenMeasures(ctx, q, project, extras, out); err != nil {
			return err
		}
	}
	return importTests(ctx, q, project, extras, out)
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
	// A combined mockup may cover several components. Use a linked source
	// directory only when it is unambiguous. The mockup page is the fallback.
	sources := map[string]string{}
	componentSources := map[string]string{}
	for _, component := range record.Components {
		if component.SourcePath == "" {
			continue
		}
		if component.DemoPath != "" && component.DemoPath != component.SourcePath {
			componentSources[component.Id] = path.Dir(component.SourcePath)
		}
		for _, id := range component.ScreenIds {
			dir := path.Dir(component.SourcePath)
			if old, ok := sources[id]; ok && old != dir {
				dir = ""
			}
			sources[id] = dir
		}
	}
	recorded := map[string]string{}
	for _, page := range record.Screens {
		dir := sources[page.Id]
		if dir == "" && page.Path != "" {
			dir = path.Dir(page.Path)
		}
		recorded[page.Id] = dir
	}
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
		if selected {
			hasScreens = true
			complete = complete && known
		}
		ids, err := assignedScreens(ctx, q, project, sp.id, sp.inventory, checks)
		if err != nil {
			return err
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
		if len(ids) == 0 {
			out.Parts = append(out.Parts, &webv1.ImportProgressPart{SprintId: sp.id, Capability: kind, AcceptanceStale: stale,
				ScreensRecorded: measure(0, 0, known), ScreensVerified: measure(0, 0, known)})
		}
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			inventory[id] = true
			dir, ok := recorded[id]
			part := &webv1.ImportProgressPart{SprintId: sp.id, ScreenId: id, Directory: dir, Capability: kind, Component: progressComponent(extras, kind, dir), AcceptanceStale: stale || (sp.phase == "done" && (!ok || !passed[id])),
				ScreensRecorded: measure(0, 1, known), ScreensVerified: measure(0, 1, known)}
			if ok {
				saved[id] = true
				part.ScreensRecorded.Count = 1
				if passed[id] {
					part.ScreensVerified.Count = 1
				}
			}
			// All assignments that own this screen must have checked it.
			if !ok || !passed[id] {
				missing[id] = true
			}
			out.Parts = append(out.Parts, part)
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
func importLeftOut(ctx context.Context, q querier, project string) ([]*webv1.ImportLeftOut, error) {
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
			if slices.Contains(picked, skipInterfaceOption) && len(options) > skipInterfaceOption {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: "interface", Answer: options[skipInterfaceOption].Label})
			}
		}
	}
	var testing string
	err = q.QueryRow(ctx, "SELECT coalesce((SELECT testing FROM import_options WHERE project_id=$1),'')", project).Scan(&testing)
	if err != nil {
		return nil, err
	}
	if testing == "discover" {
		left = append(left, &webv1.ImportLeftOut{Kind: "tests", Label: "tests", Answer: "Discover only"})
	}
	return left, nil
}
