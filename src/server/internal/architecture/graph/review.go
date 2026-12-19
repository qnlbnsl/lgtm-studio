package graph

import (
	"fmt"
	"strings"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The parity work of 2026-12-18 adds a design review of a blueprint. The dedicated agent reads one
// version of a blueprint and its specification, and answers with findings. Each finding is tied to
// a planned part of that version, so that the board can show it on the part's card. CheckReview
// checks the findings against the areas of the reviewed plan, and never against a scan.

// The bounds of a design review.
const (
	maxReviewSummary  = 1000
	maxReviewFindings = 40
	maxFindingTitle   = 120
	maxFindingDetail  = 600
)

// CheckReview checks a design review of the blueprint plan. It returns the problems that make the
// review unusable, each named by its field. Without problems it returns the findings to save: the
// texts trimmed, each part named by the identifier of its card, such as a:orders, the names of the
// parts filled in from the plan, and the planned parts that enclose them, so that the card of an
// enclosing part leads to a finding about a part inside it.
func CheckReview(plan *lgtmv1.ArchitecturePlan, review *lgtmv1.ArchitectureReviewDraft) ([]Problem, *lgtmv1.ArchitectureReviewDraft) {
	if review == nil {
		return []Problem{{Field: "review", Message: "The review is missing. Submit a summary and the findings."}}, nil
	}
	var problems []Problem
	summary := strings.TrimSpace(review.GetSummary())
	switch {
	case summary == "":
		problems = append(problems, Problem{Field: "summary", Message: "The summary is empty. Give the verdict on the blueprint in one to three sentences."})
	case len(summary) > maxReviewSummary:
		problems = append(problems, Problem{Field: "summary", Message: fmt.Sprintf("The summary is longer than %d bytes. Shorten it.", maxReviewSummary)})
	}
	if n := len(review.GetFindings()); n > maxReviewFindings {
		problems = append(problems, Problem{Field: "findings", Message: fmt.Sprintf(
			"The review has %d findings. The limit is %d: keep the most important.", n, maxReviewFindings)})
		return problems, nil
	}

	// A planned part is an area of the reviewed plan, named by its identifier or as a: and the
	// identifier. Nothing else exists to name, because no code exists.
	labels, parents := map[string]string{}, map[string]string{}
	for _, area := range plan.GetAreas() {
		if id := strings.TrimSpace(area.GetId()); id != "" {
			labels[id] = strings.TrimSpace(area.GetLabel())
			parents[id] = strings.TrimPrefix(strings.TrimSpace(area.GetParent()), "a:")
		}
	}
	// enclosing lists the planned parts around the parts of a finding, from the outermost. The walk
	// stops at a part that it met before, so a cycle of parents cannot hold it.
	enclosing := func(ids ...string) []string {
		var out []string
		seen := map[string]bool{}
		for _, id := range ids {
			seen[id] = true
		}
		for _, id := range ids {
			var chain []string
			for parent := parents[id]; parent != "" && !seen[parent]; parent = parents[parent] {
				if _, ok := labels[parent]; !ok {
					break
				}
				seen[parent] = true
				chain = append(chain, "a:"+parent)
			}
			for i := len(chain) - 1; i >= 0; i-- {
				out = append(out, chain[i])
			}
		}
		return out
	}
	part := func(reference string) (string, bool) {
		id := strings.TrimPrefix(strings.TrimSpace(reference), "a:")
		_, ok := labels[id]
		return id, ok
	}
	unknown := func(field, value string) {
		problems = append(problems, Problem{Field: field, Message: fmt.Sprintf(
			"%q names no planned part. Use the identifier of an area of the reviewed blueprint.", value)})
	}

	out := &lgtmv1.ArchitectureReviewDraft{Summary: summary}
	seen := map[string]bool{}
	for i, finding := range review.GetFindings() {
		field := fmt.Sprintf("findings[%d]", i)
		kind := finding.GetKind()
		if _, known := lgtmv1.ArchitectureReviewFindingKind_name[int32(kind)]; !known || kind == lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_UNSPECIFIED {
			problems = append(problems, Problem{Field: field + ".kind", Message: "The kind is missing. Use missing_part, unclear_responsibility, risky_dependency, specification_gap or open_question."})
		}
		from, ok := part(finding.GetItemId())
		if !ok {
			unknown(field+".item_id", finding.GetItemId())
		}
		to := ""
		if kind == lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_RISKY_DEPENDENCY {
			var toOK bool
			to, toOK = part(finding.GetToItemId())
			switch {
			case !toOK:
				unknown(field+".to_item_id", finding.GetToItemId())
			case to == from:
				problems = append(problems, Problem{Field: field + ".to_item_id", Message: "A risky dependency joins two different planned parts. Name the part on the other end."})
			}
		} else if strings.TrimSpace(finding.GetToItemId()) != "" {
			problems = append(problems, Problem{Field: field + ".to_item_id", Message: "Only a risky dependency names a second part. Leave to_item_id empty."})
		}
		title := strings.TrimSpace(finding.GetTitle())
		switch {
		case title == "":
			problems = append(problems, Problem{Field: field + ".title", Message: "The title is empty. Name the finding in a few words."})
		case len(title) > maxFindingTitle:
			problems = append(problems, Problem{Field: field + ".title", Message: fmt.Sprintf("The title is longer than %d bytes.", maxFindingTitle)})
		}
		detail := strings.TrimSpace(finding.GetDetail())
		switch {
		case detail == "":
			problems = append(problems, Problem{Field: field + ".detail", Message: "The detail is empty. Say in one or two sentences why the finding matters."})
		case len(detail) > maxFindingDetail:
			problems = append(problems, Problem{Field: field + ".detail", Message: fmt.Sprintf("The detail is longer than %d bytes.", maxFindingDetail)})
		}
		key := fmt.Sprintf("%d|%s|%s|%s", kind, from, to, strings.ToLower(title))
		if seen[key] {
			problems = append(problems, Problem{Field: field, Message: "The finding repeats an earlier one. Give each finding once."})
		}
		seen[key] = true
		saved := &lgtmv1.ArchitectureReviewFinding{Kind: kind, ItemId: "a:" + from, ItemLabel: labels[from], Title: title, Detail: detail}
		if to != "" {
			saved.ToItemId, saved.ToItemLabel = "a:"+to, labels[to]
			saved.WithinItemIds = enclosing(from, to)
		} else {
			saved.WithinItemIds = enclosing(from)
		}
		out.Findings = append(out.Findings, saved)
	}
	if len(problems) > 0 {
		return problems, nil
	}
	return nil, out
}
