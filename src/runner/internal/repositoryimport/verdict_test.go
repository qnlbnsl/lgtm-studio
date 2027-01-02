package repositoryimport

import (
	"errors"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestOptionalReviewFields(t *testing.T) {
	a := ReviewAssignment{ID: "a", Commit: "commit", Candidate: "candidate", Reviewer: "sources", Area: "sources",
		Outputs: []ReviewOutput{{ID: "guide", Area: "sources"}}}
	const header = `{"Assignment":"a","Commit":"commit","Candidate":"candidate",`
	const approved = `"Approved":true,"Checks":{"guide":"Compared guide with README."}`
	run := func(fields string) (ReviewResult, error) {
		return evaluateAnswer(a, &link.ImportReviewAnswer{Reviewer: "worker", Text: header + fields + "}"})
	}
	for _, empty := range []string{`"None"`, `"none."`, `"N/A"`, `" false "`, `false`, `null`, `""`, `[]`, `{}`} {
		r, err := run(approved + `,"Findings":["None"],"Unavailable":` + empty)
		if err != nil || !r.Approved || len(r.Findings) > 0 {
			t.Errorf("unexpected hold for %s: %v, %v", empty, r, err)
		}
	}
	for _, note := range []string{`"Baseline failed."`, `{"Detail":"Baseline failed."}`, `[{"Output":"guide","Detail":"Baseline failed."}]`} {
		r, err := run(approved + `,"Notes":` + note)
		if err != nil || !r.Approved || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "Baseline failed.") {
			t.Errorf("lost annotation %s: %v, %v", note, r, err)
		}
	}
	for _, reason := range []string{`"None of the previews loaded."`, `["Unavailable"]`, `{"reason":"offline"}`, `true`} {
		for _, vote := range []string{approved, `"Approved":false,"Notes":"Waiting."`} {
			if _, err := run(vote + `,"Unavailable":` + reason); !errors.Is(err, errUnavailable) {
				t.Errorf("outage %s: %v", reason, err)
			}
		}
	}
	if _, err := run(`"Approved":true,"Notes":"Read guide.","Unavailable":false,"Findings":["None"]`); err == nil || errors.Is(err, errUnavailable) {
		t.Error("accepted missing observations", err)
	}
	record := ReviewRecord{ID: a.ID, Area: a.Area, Reviewer: a.Reviewer}
	review := Review{Candidate: Candidate{Digest: a.Candidate, CandidateSpec: CandidateSpec{Outputs: a.Outputs}}}
	for _, fields := range []string{
		`"Approved":false,"Findings":"Wrong command."`,
		`"Approved":false,"Findings":{"guide":"Wrong command."}`,
		`"Approved":false,"Notes":["Wrong command."],"Findings":[]`,
		`"Approved":false,"Checks":{"guide":"Wrong command."},"Unavailable":"None"`,
		`"Approved":false,"Findings":"Wrong command.","Unavailable":"Offline"`,
		approved + `,"Findings":["None","Wrong command."]`,
	} {
		r, err := run(fields)
		if err != nil || r.Approved || !review.accepts(record, r) || len(r.Findings) != 1 || !strings.Contains(r.Findings[0].Detail, "Wrong command.") {
			t.Errorf("lost rejection %s: %v, %v", fields, r, err)
		}
	}
}
