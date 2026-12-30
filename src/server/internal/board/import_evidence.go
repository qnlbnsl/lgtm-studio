package board

import (
	"cmp"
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

const partialBrowserReview = "Continue the remaining browser checks."

// A standalone last line always goes straight to the verdict decoder.
// For a verdict after prose, only fences span lines.
func verdictLine(answer string) string {
	answer = strings.TrimSpace(answer)
	start := strings.LastIndexByte(answer, '\n') + 1
	line := strings.TrimSpace(answer[start:])
	if !strings.HasSuffix(line, "}") {
		return ""
	}
	// Walk back from the closing brace, ignoring braces in JSON strings.
	// Earlier examples and path parameters can contain their own braces.
	depth, quoted := 0, false
	i := len(line) - 1
	for ; i >= 0; i-- {
		if line[i] == '"' {
			j := i - 1
			for j >= 0 && line[j] == '\\' {
				j--
			}
			if (i-j)%2 == 1 {
				quoted = !quoted
			}
		}
		if quoted {
			continue
		}
		switch line[i] {
		case '}':
			depth++
		case '{':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if i < 0 {
		return ""
	}
	if i == 0 {
		return line
	}
	var fence string
	for text := range strings.SplitSeq(answer[:start]+line[:i], "\n") {
		text = strings.TrimSpace(text)
		if fence != "" {
			if strings.HasPrefix(text, fence) && strings.Trim(text, fence[:1]) == "" {
				fence = ""
			}
		} else if strings.HasPrefix(text, "~~~") || strings.HasPrefix(text, "```") {
			fence = text[:len(text)-len(strings.TrimLeft(text, text[:1]))]
		}
	}
	if fence != "" {
		return ""
	}
	var quote, prev rune
	for _, r := range line[:i] {
		if quote != 0 {
			if r == quote && prev != '\\' {
				quote = 0
			}
		} else {
			switch r {
			case '`', '"':
				quote = r
			case '\'':
				if prev == 0 || prev == ' ' || prev == ':' {
					quote = r
				}
			case '“':
				quote = '”'
			case '‘':
				quote = '’'
			case '«':
				quote = '»'
			}
		}
		prev = r
	}
	if quote != 0 {
		return ""
	}
	return line[i:]
}

func parseImportVerdict(checks []*acceptance.Check, answer string, findings *[]*linkv1.Finding) (pass bool, reason string, malformed bool) {
	var verdict struct {
		Pass        *bool             `json:"pass"`
		Checks      []checkResult     `json:"checks"`
		Incomplete  bool              `json:"incomplete"`
		Unavailable string            `json:"unavailable"`
		Findings    []json.RawMessage `json:"findings"`
	}
	d := json.NewDecoder(strings.NewReader(verdictLine(answer)))
	d.DisallowUnknownFields()
	if d.Decode(&verdict) != nil || d.Decode(new(any)) != io.EOF || verdict.Pass == nil || verdict.Findings == nil || len(verdict.Findings) > 64 {
		return false, "The reviewer did not submit the assigned checklist. Retry the review using the required verdict.", true
	}
	if verdict.Incomplete {
		if *verdict.Pass || len(verdict.Findings) != 0 || verdict.Unavailable != "" {
			return false, "Submit a partial browser review separately from a verdict.", true
		}
		return false, partialBrowserReview, true
	}
	if why := strings.TrimSpace(verdict.Unavailable); why != "" {
		if *verdict.Pass || len(verdict.Findings) > 0 || strings.ContainsRune(why, 0) {
			return false, "Report a missing capability separately from a product verdict.", true
		}
		return false, "Verification capability unavailable. " + cut(why, 512) + ". Use a suitable runner or restore access before retrying.", true
	}
	// Legacy string findings stay blocking. A scored finding must name an
	// assigned check. Repeated reports count once at their highest impact.
	seen := map[string]*linkv1.Finding{}
	for _, raw := range verdict.Findings {
		var issue struct {
			ID   string
			Risk *uint32 `json:"risk_score"`
			Text string
		}
		if len(raw) > 0 && raw[0] == '"' {
			if json.Unmarshal(raw, &issue.Text) != nil {
				return false, "Invalid review finding.", true
			}
			issue.Risk = proto.Uint32(ReviewMajor)
		} else {
			decoder := json.NewDecoder(strings.NewReader(string(raw)))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&issue) != nil || issue.Risk == nil || !slices.ContainsFunc(checks, func(c *acceptance.Check) bool { return c.Id == issue.ID }) {
				return false, "Each finding needs an assigned check ID, a risk score and a consequence.", true
			}
		}
		label := strings.TrimSpace(issue.Text)
		if label == "" || strings.ContainsRune(label, 0) {
			return false, "The reviewer needs to describe the failure.", true
		}
		if issue.ID != "" {
			label = issue.ID + " " + label
		}
		key := strings.ToLower(strings.Join(strings.Fields(label), " "))
		if previous := seen[key]; previous != nil {
			if previous.GetRiskScore() < *issue.Risk {
				previous.RiskScore = issue.Risk
			}
			continue
		}
		f := &linkv1.Finding{Text: cut(label, 384), RiskScore: issue.Risk}
		seen[key] = f
		*findings = append(*findings, f)
	}
	var blocking []string
	for _, f := range *findings {
		if f.GetRiskScore() >= ReviewMajor {
			blocking = append(blocking, f.Text)
		}
	}
	if len(blocking) > 0 {
		return false, cut("Review failed. "+strings.Join(blocking, ". "), 3000), false
	}
	if !*verdict.Pass && len(*findings) > 0 {
		return false, "A failed check needs a major finding or blocker. For verified minor findings, return a passing checklist.", true
	}
	if !*verdict.Pass {
		return false, "The reviewer needs to describe the failure.", true
	}
	// Minor findings never waive an omitted or invalid check.
	var lines []string
	for _, r := range verdict.Checks {
		if strings.ContainsAny(r.ID+r.Evidence, "\r\n\x00") {
			return false, "Each result must be a single line.", true
		}
		if !slices.ContainsFunc(checks, func(c *acceptance.Check) bool { return c.Id == r.ID }) {
			return false, fmt.Sprintf("Incomplete review. %q is not an assigned check. Retry with the assigned checks.", cut(r.ID, 64)), true
		}
		lines = append(lines, r.ID+": "+r.Evidence)
	}
	if err := acceptance.Evidence(checks, strings.Join(lines, "\n")); err != nil {
		return false, "Incomplete review. " + err.Error() + ". Retry with the assigned checks.", true
	}
	summary := fmt.Sprintf("Independent review passed all %d assigned checks.", len(checks))
	if len(*findings) > 0 {
		summary += fmt.Sprintf(" Recorded %d minor findings in Reviews. No repair is required.", len(*findings))
	}
	return true, summary, false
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
func validateImportRecords(ctx context.Context, q querier, project, sprint string, checks []*acceptance.Check) (string, error) {
	var tree string
	var screens map[string]bool
	linked, standalone := acceptance.ComponentChecks(checks)
	for _, c := range checks {
		if key := acceptance.Tag(c, "suite"); key != "" {
			run, _, ok := strings.Cut(c.Evidence, " ")
			if named := cmp.Or(c.GetObservation().GetRunId(), acceptance.ReadClaim(c.Evidence).Run); named != "" {
				run, ok = named, true
			}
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
