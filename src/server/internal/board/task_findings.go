package board

import (
	"fmt"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The findings of the review of a single task. They belong to no review round, so they count no
// points and get no record of their own. The server puts them before the summary of the review, and
// they go wherever the summary goes.

const (
	maxTaskFindings     = 48
	maxFindingTextBytes = 384
)

// RiskSeverity returns the severity of a risk score.
func RiskSeverity(risk uint32) linkv1.FindingSeverity {
	switch {
	case risk >= ReviewBlocker:
		return linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER
	case risk >= ReviewMajor:
		return linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR
	default:
		return linkv1.FindingSeverity_FINDING_SEVERITY_MINOR
	}
}

// taskFindings returns the findings as a list to put before the summary, and a sentence for each
// problem. A round stays open while a counted finding is a major or a blocker, so a pass of a single
// task takes only minor findings.
func taskFindings(findings []*linkv1.Finding, pass bool) (string, []string) {
	if len(findings) == 0 {
		return "", nil
	}
	if len(findings) > maxTaskFindings {
		return "", []string{"A review gives at most 48 findings."}
	}
	var list strings.Builder
	list.WriteString("Findings:\n")
	var unrated, unclear, blocking []string
	for i, f := range findings {
		number := strconv.Itoa(i + 1)
		severity := f.GetSeverity()
		if f.RiskScore != nil {
			severity = max(severity, RiskSeverity(f.GetRiskScore()))
		}
		text := strings.Join(strings.Fields(f.GetText()), " ")
		if !validLine(text, maxFindingTextBytes) {
			unclear = append(unclear, number)
		}
		word, known := severityWords[severity]
		if !known {
			unrated = append(unrated, number)
		} else if pass && severity != linkv1.FindingSeverity_FINDING_SEVERITY_MINOR {
			blocking = append(blocking, number)
		}
		if place := strings.Join(strings.Fields(f.GetStatement()), " "); place != "" {
			word += ", " + cut(place, 64)
		}
		fmt.Fprintf(&list, "- %s: %s\n", word, text)
	}
	var problems []string
	if len(unclear) > 0 {
		problems = append(problems, "These findings need a nonblank text of at most 384 bytes: "+strings.Join(unclear, ", ")+".")
	}
	if len(unrated) > 0 {
		problems = append(problems, "These findings need the severity minor, major or blocker: "+strings.Join(unrated, ", ")+".")
	}
	if len(blocking) > 0 {
		problems = append(problems, "A pass takes only minor findings, and these are major or blocker: "+strings.Join(blocking, ", ")+
			". Give the verdict changes when the work needs repair.")
	}
	list.WriteByte('\n')
	return list.String(), problems
}

var severityWords = map[linkv1.FindingSeverity]string{
	linkv1.FindingSeverity_FINDING_SEVERITY_MINOR:   "minor",
	linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR:   "major",
	linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER: "blocker",
}

// cutPost cuts the text of a post about a task's result and tells the reader where the rest is.
func cutPost(text, taskID string) string {
	if len(text) <= maxPostBytes {
		return text
	}
	tail := "\n\nThis post is cut here. Read the whole result with read_task " + taskID + "."
	return cut(text, maxPostBytes-len(tail)) + tail
}
