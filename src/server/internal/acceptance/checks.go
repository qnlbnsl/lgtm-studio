// Package acceptance derives the required checks from the saved scope. A
// verifier can supply evidence, but cannot supply the list being measured.
package acceptance

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
)

type Check = webv1.AcceptanceCheck

// A checklist item is a line beginning with "- ". Legacy prose is a single
// obligation. Keep the surrounding context in the first item so adding a
// bullet cannot remove an earlier obligation.
func Checks(key, text, fallback string) []*Check {
	text = strings.TrimSpace(text)
	if text == "" {
		text = strings.TrimSpace(fallback)
	}
	if text == "" {
		return nil
	}
	var parts []string
	var intro string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if item, ok := strings.CutPrefix(line, "- "); ok {
			parts = append(parts, strings.TrimSpace(item))
		} else if len(parts) > 0 {
			parts[len(parts)-1] += "\n" + line
		} else {
			intro = strings.TrimSpace(intro + "\n" + line)
		}
	}
	if len(parts) == 0 {
		parts = []string{intro}
		intro = ""
	}
	rev := sha256.Sum256([]byte(key + "\x00" + text))
	var checks []*Check
	for i, expected := range parts {
		label := titles.FromText(expected)
		if i == 0 && intro != "" {
			expected = intro + "\n" + expected
		}
		if label == "" {
			label = fmt.Sprintf("Check %d", i+1)
		}
		checks = append(checks, &Check{Id: fmt.Sprintf("%x-%d", rev[:8], i+1), Label: label, ExpectedResult: expected, State: "pending"})
	}
	return checks
}

func Set(checks []*Check, state, verifier, candidate string) {
	for _, c := range checks {
		c.State = state
		c.VerifierAgentId = verifier
		c.Candidate = candidate
	}
}

// Placeholder stands for the evidence in every brief and refusal, and Format is the form of an
// evidence line. A result that still holds a placeholder is no evidence.
const (
	Placeholder = "<evidence>"
	Format      = "<identifier>: " + Placeholder

	minResultBytes = 8

	// Briefs before issue 2714 was closed used this one for a long list of checks.
	oldPlaceholder = "<observed evidence>"
)

// Vague reports whether a text is no specific result of a check. The name of a method is no result.
// A named test run can stand alone here. Only the records tell whether Studio knows it.
func Vague(result string) bool {
	return unspecific(result) || !Observed(result) && ReadClaim(result).Run == "" && !RunForm.MatchString(result)
}

func unspecific(result string) bool {
	return len(result) < minResultBytes || len(result) > 2048 || strings.ContainsRune(result, 0) ||
		strings.Contains(result, Placeholder) || strings.Contains(result, oldPlaceholder)
}

// Evidence lines use the same order and keys the server sent to this reviewer.
// Every other line of the summary is a free-form explanation.
func Instructions(checks []*Check) string {
	var b strings.Builder
	b.WriteString("\nAcceptance checklist. Independently verify each check against the actual candidate. On a pass, the summary needs one line per check in this exact format, replacing the placeholder with a specific observed result or reference on the same line. Other lines are kept as your explanation. For a [suite:key] check name a run of that suite. " + MethodGuide + "\n")
	for _, c := range checks {
		fmt.Fprintf(&b, "%s: "+Placeholder+"  (%s)\n", c.Id, c.ExpectedResult)
	}
	return b.String()
}

// evidenceLine is a line whose first part has the form of a check's identifier. Marks around the
// identifier do not count: a list item, a checkbox, a quotation, bold text or code. A heading is
// explanation. The rule is the same for an assigned, a repeated and an unknown identifier.
var evidenceLine = regexp.MustCompile("^[^\\pL\\pN#]*(?:[0-9]+[.)][^\\pL\\pN#]*)?(?:\\[[xX]\\][^\\pL\\pN#]*)?([a-f0-9]{16}-[0-9]+)[^\\pL\\pN:]*:(?:[*_`~]+(?:\\s|$))?(.*)$")

// Evidence takes the result of each check from the evidence lines of a summary. The evidence is the
// rest of the identifier's own line, and any other line is explanation. The error names every check
// that still lacks a result, and every line that belongs to no check or repeats one.
func Evidence(checks []*Check, summary string) error {
	return readEvidence(checks, summary, Vague)
}

// SavedEvidence reads the summary of a verdict that already counts. The rules for the method in front
// of an observation are younger than some of them, so they do not apply again.
func SavedEvidence(checks []*Check, summary string) error {
	return readEvidence(checks, summary, unspecific)
}

func readEvidence(checks []*Check, summary string, refused func(string) bool) error {
	if len(checks) == 0 {
		return errors.New("No check is assigned")
	}
	assigned := make(map[string]*Check, len(checks))
	for _, c := range checks {
		assigned[c.Id] = c
	}
	seen := map[string]bool{}
	var missing, vague, repeated, unknown []string
	for line := range strings.Lines(summary) {
		match := evidenceLine.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		id, evidence := match[1], strings.TrimSpace(match[2])
		check := assigned[id]
		switch {
		case check == nil:
			unknown = append(unknown, id[:min(len(id), 32)])
		case seen[id]:
			repeated = append(repeated, id)
		case refused(evidence):
			vague = append(vague, id)
		default:
			check.Evidence = evidence
		}
		seen[id] = true
	}
	for _, c := range checks {
		if !seen[c.Id] {
			missing = append(missing, c.Id)
		}
	}
	if len(missing)+len(vague)+len(repeated)+len(unknown) > 0 {
		return &Incomplete{missing, vague, repeated, unknown}
	}
	return nil
}

// Incomplete names the checks of a pass that lack a result, and the lines that give none.
type Incomplete struct{ missing, vague, repeated, unknown []string }

func (e *Incomplete) Error() string {
	text := e.others()
	if len(e.missing) == 0 {
		return text
	}
	if text != "" {
		text += ". "
	}
	text += "No evidence line for "
	return text + List(e.missing, ", ", maxProblemBytes-len(text))
}

// Repair returns the problems of a summary and the exact line to send for each missing check.
func (e *Incomplete) Repair() string {
	text := e.others()
	if text != "" {
		text += ". "
	}
	if len(e.missing) == 0 {
		return strings.TrimSpace(text)
	}
	text += "Add these lines:\n"
	lines := make([]string, len(e.missing))
	for i, id := range e.missing {
		lines[i] = id + ": " + Placeholder
	}
	return text + List(lines, "\n", maxProblemBytes-len(text))
}

// others names every kind of problem except the missing checks. Those form the longest list, so
// they take the room that the others leave.
func (e *Incomplete) others() string {
	var problems []string
	for _, p := range []struct {
		what string
		ids  []string
	}{
		{"No specific result of 8 to 2,048 bytes for ", e.vague},
		{"More than one line for ", e.repeated},
		{"Not an assigned check: ", e.unknown},
	} {
		if len(p.ids) > 0 {
			problems = append(problems, p.what+List(p.ids, ", ", 60))
		}
	}
	return strings.Join(problems, ". ")
}

// maxProblemBytes is the share of the evidence in a refusal, which holds at most 1,024 bytes.
const maxProblemBytes = 600

// List joins names within a number of bytes. A longer list ends with the number of the others, and
// it always holds the first name.
func List(names []string, separator string, room int) string {
	text := names[0]
	for i, name := range names[1:] {
		more := fmt.Sprintf(" and %d more", len(names)-1-i)
		reserve := len(more)
		if i == len(names)-2 {
			reserve = 0
		}
		if len(text)+len(separator)+len(name)+reserve > room {
			return text + more
		}
		text += separator + name
	}
	return text
}

// Stored results apply only to the same checks, in their original order.
func Restore(expected []*Check, raw string) bool {
	var saved []*Check
	if raw == "" || json.Unmarshal([]byte(raw), &saved) != nil || len(saved) != len(expected) || len(expected) == 0 {
		return false
	}
	for i, c := range expected {
		if saved[i] == nil || saved[i].Id != c.Id || saved[i].ExpectedResult != c.ExpectedResult {
			return false
		}
	}
	copy(expected, saved)
	return true
}

// Tag reads an explicit verification target at the beginning of a check.
// It never infers work from words like "no screens" in a backend assignment.
func Tag(check *Check, kind string) string {
	for _, line := range strings.Split(check.ExpectedResult, "\n") {
		v, yes := strings.CutPrefix(strings.TrimSpace(line), "["+kind+":")
		if yes {
			if target, _, ok := strings.Cut(v, "]"); ok {
				return strings.TrimSpace(target)
			}
		}
	}
	return ""
}
