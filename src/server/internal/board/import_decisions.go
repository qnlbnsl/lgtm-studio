package board

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// An amendment is an explicit replacement, never an inference from arbitrary
// chat, evidence, or text that happens to mention another statement.
var amendment = regexp.MustCompile(`(?i)^amend statement ([1-9][0-9]*):[[:space:]]*\S`)

func amendmentTarget(text string) int {
	match := amendment.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0
	}
	n, _ := strconv.Atoi(match[1])
	return n
}

func checkImportAmendment(text string, proposed, agreed bool, items map[int]statementRow) error {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "amend statement") {
		return nil
	}
	target := items[amendmentTarget(text)]
	if !agreed || !proposed || target.Number == 0 || target.Removed || target.Pending || target.Exclusion || amendmentTarget(target.Text) != 0 {
		return invalid("Use a new proposal beginning Amend statement N: with the existing deliverable number and the complete revised requirement.")
	}
	return nil
}

// Called after decideAdditions. Only proposals the owner actually accepted
// replace a goal. The original text and every decision stay in the end result.
func importItems(items map[int]statementRow) (map[int][]int32, error) {
	links := map[int][]int32{}
	var amendments []int
	for n, item := range items {
		if !item.Proposed || item.Pending || item.Removed || item.Dropped || item.Exclusion || amendmentTarget(item.Text) == 0 {
			continue
		}
		amendments = append(amendments, n)
	}
	sort.Ints(amendments)
	for _, n := range amendments {
		item := items[n]
		target := amendmentTarget(item.Text)
		original, ok := items[target]
		if !ok || original.Removed || original.Pending || original.Exclusion || original.Dropped || target >= n || amendmentTarget(original.Text) != 0 {
			return nil, importProblem("Restore the original deliverable before applying an amendment.")
		}
		if len(links[target]) == 0 {
			links[target] = []int32{int32(target)}
		}
		links[target] = append(links[target], int32(n))
		if len(links[target]) > maxSprintStatements {
			return nil, importProblem("This deliverable has too many amendments.")
		}
		_, replacement, _ := strings.Cut(item.Text, ":")
		original.Text = fmt.Sprintf("Owner-approved revision (statement %d replaces statement %d).\n%s", n, target, strings.TrimSpace(replacement))
		items[target] = original
		delete(items, n)
	}
	return links, nil
}
