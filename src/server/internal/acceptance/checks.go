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

// Format is the form of an evidence line. A line that still holds its placeholder is no evidence.
const Format = "<identifier>: " + placeholder

const placeholder = "<evidence>"

// Evidence lines use the same order and keys the server sent to this reviewer.
// Every other line of the summary is a free-form explanation.
func Instructions(checks []*Check) string {
	var b strings.Builder
	b.WriteString("\nAcceptance checklist. Independently verify each check against the actual candidate. On a pass, the summary needs one line per check in this exact format, replacing the placeholder with a specific observed result or reference on the same line. Other lines are kept as your explanation. For a [suite:key] check start the evidence with the Studio run identifier and a space.\n")
	for _, c := range checks {
		fmt.Fprintf(&b, "%s: "+placeholder+"  (%s)\n", c.Id, c.ExpectedResult)
	}
	return b.String()
}

// evidenceLine is a line whose first part has the form of a check's identifier. A list marker and
// the Markdown marks of bold text or code around the identifier do not count.
var evidenceLine = regexp.MustCompile("^(?:(?:[-*+]|[0-9]+[.)])\\s+)?[*_`]*([a-f0-9]{16}-[0-9]+)[*_`]*\\s*:(?:\\*\\*)?(.*)$")

// Keyed reports whether a text has a line for a check, assigned or not.
func Keyed(text string) bool {
	for line := range strings.Lines(text) {
		if evidenceLine.MatchString(strings.TrimSpace(line)) {
			return true
		}
	}
	return false
}

// Evidence takes the result of each check from the evidence lines of a summary. The evidence is the
// rest of the identifier's own line, and any other line is explanation. The error names every check
// that still lacks a result, and every line that belongs to no check or repeats one.
func Evidence(checks []*Check, summary string) error {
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
			unknown = append(unknown, id)
		case seen[id]:
			repeated = append(repeated, id)
		case len(evidence) < 8 || len(evidence) > 2048 || strings.Contains(evidence, placeholder) || strings.ContainsRune(evidence, 0):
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
	var problems []string
	for _, p := range []struct {
		what string
		ids  []string
		most int
	}{
		{"No evidence line for ", missing, 24},
		{"No specific result of 8 to 2,048 bytes for ", vague, 4},
		{"More than one line for ", repeated, 3},
		{"Not an assigned check: ", unknown, 3},
	} {
		if len(p.ids) > 0 {
			problems = append(problems, p.what+list(p.ids, p.most))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, ". "))
	}
	return nil
}

// list joins identifiers. A refusal holds at most 1,024 bytes, so a long list ends with the number
// of the others.
func list(ids []string, most int) string {
	if len(ids) <= most {
		return strings.Join(ids, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(ids[:most], ", "), len(ids)-most)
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
