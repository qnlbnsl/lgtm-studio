// Package acceptance derives the required checks from the saved scope. A
// verifier can supply evidence, but cannot supply the list being measured.
package acceptance

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

// Evidence lines use the same order and keys the server sent to this reviewer.
// The numbered lines are intentionally separate from a free-form explanation.
func Instructions(checks []*Check) string {
	var b strings.Builder
	b.WriteString("\nAcceptance checklist. Independently verify each check against the actual candidate. On a pass, provide one line per check in this exact format, replacing the placeholder with a specific observed result or reference. For a [suite:key] check start the evidence with the Studio run identifier and a space.\n")
	for _, c := range checks {
		fmt.Fprintf(&b, "%s: <evidence>  (%s)\n", c.Id, c.ExpectedResult)
	}
	return b.String()
}

func Evidence(checks []*Check, lines string) error {
	waiting := make(map[string]*Check, len(checks))
	for _, c := range checks {
		waiting[c.Id] = c
	}
	for _, line := range strings.Split(strings.TrimSpace(lines), "\n") {
		id, evidence, ok := strings.Cut(strings.TrimSpace(line), ":")
		check := waiting[id]
		if !ok || check == nil {
			return fmt.Errorf("unknown or repeated acceptance check %q", id)
		}
		evidence = strings.TrimSpace(evidence)
		if len(evidence) < 8 || len(evidence) > 2048 || strings.Contains(evidence, "<evidence>") || strings.ContainsRune(evidence, 0) {
			return fmt.Errorf("provide a specific result for check %s", id)
		}
		check.Evidence = evidence
		delete(waiting, id)
	}
	if len(waiting) > 0 || len(checks) == 0 {
		return fmt.Errorf("verify each of the %d assigned checks once", len(checks))
	}
	return nil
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
