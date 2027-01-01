package board

import (
	"fmt"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
)

const (
	ReviewMajor   = 150
	ReviewBlocker = 400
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
	// Each sentence has a fixed share, so that a refusal with every kind of problem stays whole.
	var problems []string
	if len(unclear) > 0 {
		problems = append(problems, "No text of 1 to 384 bytes in finding "+acceptance.List(unclear, ", ", 24)+".")
	}
	if len(unrated) > 0 {
		problems = append(problems, "No severity in finding "+acceptance.List(unrated, ", ", 24)+".")
	}
	if len(blocking) > 0 {
		problems = append(problems, "A pass takes only minor findings, so give the verdict changes for finding "+acceptance.List(blocking, ", ", 24)+".")
	}
	list.WriteByte('\n')
	return list.String(), problems
}

var severityWords = map[linkv1.FindingSeverity]string{
	linkv1.FindingSeverity_FINDING_SEVERITY_MINOR:   "minor",
	linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR:   "major",
	linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER: "blocker",
}

// excerpt cuts a text of a task's result to a number of bytes, and names the task that holds all of it.
func excerpt(text string, limit int, taskID string) string {
	if len(text) <= limit {
		return text
	}
	tail := "… The text is cut here. Task " + taskID + " holds all of it."
	return cut(text, limit-len(tail)) + tail
}
