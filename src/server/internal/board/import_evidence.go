package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"google.golang.org/protobuf/proto"
)

type checkResult struct {
	ID       string `json:"id"`
	Evidence string `json:"evidence"`
}

func reviewVerdict(checks []*acceptance.Check, answer string) (pass bool, reason string, malformed bool) {
	var verdict struct {
		Pass     *bool         `json:"pass"`
		Checks   []checkResult `json:"checks"`
		Findings []string      `json:"findings"`
	}
	answer = strings.TrimSpace(answer)
	d := json.NewDecoder(strings.NewReader(answer[strings.LastIndexByte(answer, '\n')+1:]))
	d.DisallowUnknownFields()
	if d.Decode(&verdict) != nil || d.Decode(new(any)) != io.EOF || verdict.Pass == nil || verdict.Findings == nil || strings.ContainsRune(strings.Join(verdict.Findings, ""), 0) {
		return false, "The reviewer did not submit the assigned checklist. Retry the review using the required verdict.", true
	}
	if !*verdict.Pass || len(verdict.Findings) != 0 {
		if strings.TrimSpace(strings.Join(verdict.Findings, "")) == "" {
			return false, "The reviewer needs to describe the failure.", true
		}
		return false, cut("Review failed. "+strings.Join(verdict.Findings, ". "), 3000), false
	}
	var lines []string
	for _, r := range verdict.Checks {
		if strings.ContainsAny(r.ID+r.Evidence, "\r\n") {
			return false, "Each result must be a single line.", true
		}
		lines = append(lines, r.ID+": "+r.Evidence)
	}
	if err := acceptance.Evidence(checks, strings.Join(lines, "\n")); err != nil {
		return false, "Incomplete review. " + err.Error() + ". Retry with the assigned checks.", true
	}
	return true, fmt.Sprintf("Independent review passed all %d assigned checks.", len(checks)), false
}

func importExclusions(ctx context.Context, q querier, project string) (string, error) {
	items, err := readStatements(ctx, q, project)
	if err != nil {
		return "", err
	}
	var ns []int
	for n, s := range items {
		if s.Exclusion && !s.Removed && !s.Pending {
			ns = append(ns, n)
		}
	}
	slices.Sort(ns)
	var b strings.Builder
	for _, n := range ns {
		fmt.Fprintf(&b, "\nE%d. %s", n, items[n].Text)
	}
	return b.String(), nil
}

// Check stored records in addition to the independent review. A report cannot
// invent a test run or relabel a different screen as an agreed deliverable.
func validateImportRecords(ctx context.Context, q querier, project string, checks []*acceptance.Check) (string, error) {
	var tree string
	var screens map[string]bool
	structured := slices.ContainsFunc(checks, func(c *acceptance.Check) bool { return acceptance.Tag(c, "components") != "" })
	for _, c := range checks {
		if key := acceptance.Tag(c, "suite"); key != "" {
			run, _, ok := strings.Cut(c.Evidence, " ")
			if !ok {
				return "Supply a test run identifier followed by the observed result for " + key + ".", nil
			}
			candidate, err := verifyRun(ctx, q, project, key, run)
			if err != nil {
				return "", err
			}
			if candidate == "" || tree != "" && candidate != tree {
				return "Provide a completed run of " + key + " on the same tree, using the current test configuration.", nil
			}
			tree = candidate
		}
		if file := acceptance.Tag(c, "design"); file != "" {
			var raw []byte
			err := q.QueryRow(ctx, "SELECT record FROM design_file_revisions WHERE repository_id=(SELECT repository_id FROM projects WHERE id=$1) ORDER BY revision DESC LIMIT 1", project).Scan(&raw)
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
			if err != nil || proto.Unmarshal(raw, &record) != nil || len(record.Screens) == 0 {
				return "Record the approved mockup screens before completion.", nil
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
			if structured {
				if reason := componentCoverage(&record); reason != "" {
					return reason, nil
				}
			}
			for _, f := range record.Fields {
				if f.Match == linkv1.FieldMatch_FIELD_MATCH_UNCHECKED || f.Match == linkv1.FieldMatch_FIELD_MATCH_UNSPECIFIED {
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

// Source and demo objects are resolved at the pinned commit by record_mocks.
// A reviewer must still exercise the controls and check actual reuse.
func componentCoverage(record *linkv1.RecordMocksRequest) string {
	screenPaths := map[string]bool{}
	for _, screen := range record.Screens {
		screenPaths[screen.Path] = true
		for _, state := range screen.States {
			screenPaths[state.Path] = true
		}
	}
	covered := map[string]bool{}
	for _, component := range record.Components {
		if component.SourcePath == "" || component.DemoPath == "" || component.SourcePath == component.DemoPath || screenPaths[component.DemoPath] || screenPaths[component.SourcePath] || len(component.ScreenIds) == 0 {
			return "Give each component a committed source, a separate interactive demo and the screens that use it. Check " + component.Name + "."
		}
		for _, id := range component.ScreenIds {
			covered[id] = true
		}
	}
	for _, screen := range record.Screens {
		if !covered[screen.Id] {
			return "Link " + screen.Name + " to its reusable components with source paths and demos. A capture alone cannot complete the import."
		}
	}
	return ""
}
