package repositoryimport

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// Keep optional fields independent from the typed checks and identity fields.
// Reviewers sometimes send a scalar instead of a one-element array.
func verdictItems(raw json.RawMessage) []json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] != '[' {
		return []json.RawMessage{raw}
	}
	var items []json.RawMessage
	_ = json.Unmarshal(raw, &items)
	return items
}

func verdictPlaceholder(text string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(text), ".")) {
	case "", "none", "n/a", "false":
		return true
	}
	return false
}

// Keep structured notes readable even when their keys are unfamiliar. A
// nonempty structured outage must still hold the review for an explicit retry.
func verdictText(raw json.RawMessage) []string {
	var out []string
	for _, item := range verdictItems(raw) {
		if string(item) == "null" || string(item) == "false" || string(item) == "{}" {
			continue
		}
		text := string(item)
		if item[0] == '"' {
			_ = json.Unmarshal(item, &text)
		}
		if text = reviewText(text); !verdictPlaceholder(text) {
			out = append(out, text)
		}
	}
	return out
}

func verdictFindings(raw json.RawMessage) []json.RawMessage {
	return slices.DeleteFunc(verdictItems(raw), func(item json.RawMessage) bool {
		var text string
		return item[0] == '"' && json.Unmarshal(item, &text) == nil && verdictPlaceholder(text)
	})
}

// Only an explicit negative vote can elevate observations to objections.
// An unavailable check has no vote. Actual findings still take precedence.
func (v negativeAnswer) objections(notes []string, unavailable string) []json.RawMessage {
	findings := verdictFindings(v.Findings)
	if len(findings) > 0 || v.Approved == nil || *v.Approved || unavailable != "" {
		return findings
	}
	add := func(output, detail string) {
		if !verdictPlaceholder(detail) {
			b, _ := json.Marshal(ReviewFinding{Output: output, Detail: detail})
			findings = append(findings, b)
		}
	}
	for _, note := range notes {
		add("", note)
	}
	if len(findings) == 0 {
		var checks map[string]string
		if json.Unmarshal(v.Checks, &checks) == nil {
			for _, id := range slices.Sorted(maps.Keys(checks)) {
				add(id, checks[id])
			}
		}
	}
	return findings
}
