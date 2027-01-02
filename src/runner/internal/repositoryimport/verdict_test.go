package repositoryimport

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func checkSubmission(t *testing.T, c Candidate, previous []byte, answer *link.ImportReviewAnswer) (*link.CheckedImportAnswer, error) {
	t.Helper()
	data, err := proto.Marshal(&link.ImportReviewSubmission{Commit: c.Commit, PreviousReview: previous, Answer: answer})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	op := &link.CheckImportAnswer{ProjectId: c.Project, Size: uint64(len(data)), Sha256: sum[:]}
	return CheckImportAnswer(op, data)
}

func TestReviewToolValidatesTheFrozenAssignment(t *testing.T) {
	c := reviewFixture(t)
	c.Previews = []string{"saved/index.html"}
	for i := range c.Outputs {
		if c.Outputs[i].ID == "guide" {
			c.Outputs[i].Area = "interface"
		}
	}
	c.Digest = c.digest()
	r := Review{Candidate: c, Assignments: []ReviewRecord{{ID: "a", Area: "interface", Reviewer: "slot"}}}
	r.summarize()
	pending, _ := json.Marshal(r)
	answer := &link.ImportReviewAnswer{Assignment: "a", Reviewer: "worker", ObservedPreviews: c.Previews,
		Verdict: &link.SubmitImportReviewRequest{Commit: c.Commit, Candidate: c.Digest, Assignment: "a", Approved: proto.Bool(true),
			Checks: []*link.ImportReviewCheck{{Output: "guide", Detail: "Compared the guide with the saved example."}}}}
	call := func(answer *link.ImportReviewAnswer, previous []byte) (*link.CheckedImportAnswer, error) {
		return checkSubmission(t, c, previous, answer)
	}
	check := func(answer *link.ImportReviewAnswer, problem string) {
		t.Helper()
		out, err := call(answer, pending)
		if err != nil || out.Manifest != c.Digest || out.Commit != c.Commit ||
			(problem == "" && out.Problem != "") || !strings.Contains(out.Problem, problem) {
			t.Fatalf("expected refusal %q, got %v, %v", problem, out, err)
		}
	}
	check(answer, "")
	if _, err := call(answer, []byte(strings.Replace(string(pending), r.Digest, "bad digest", 1))); err == nil {
		t.Fatal("accepted modified pending review")
	}
	for _, tt := range []struct {
		problem string
		edit    func(*link.ImportReviewAnswer)
	}{
		{"independent", func(a *link.ImportReviewAnswer) { a.Reviewer = "producer" }},
		{"not pending", func(a *link.ImportReviewAnswer) { a.Assignment = "wrong" }},
		{"does not match", func(a *link.ImportReviewAnswer) { a.Verdict.Assignment = "other" }},
		{"does not match", func(a *link.ImportReviewAnswer) { a.Verdict.Commit = "other" }},
		{"does not match", func(a *link.ImportReviewAnswer) { a.Verdict.Candidate = "other" }},
		{"saved/index.html", func(a *link.ImportReviewAnswer) { a.ObservedPreviews = nil }},
		{"submit_import_review", func(a *link.ImportReviewAnswer) { a.Verdict = nil }},
		{"Missing a check of guide", func(a *link.ImportReviewAnswer) { a.Verdict.Checks = nil }},
		{"Duplicate check", func(a *link.ImportReviewAnswer) { a.Verdict.Checks = append(a.Verdict.Checks, a.Verdict.Checks[0]) }},
		{"specific observation", func(a *link.ImportReviewAnswer) { a.Verdict.Checks[0].Detail = "guide" }},
		{"assigned output", func(a *link.ImportReviewAnswer) { a.Verdict.Checks[0].Output = "another" }},
		{"unavailable", func(a *link.ImportReviewAnswer) { a.Verdict.Unavailable = "Offline." }},
		{"approved", func(a *link.ImportReviewAnswer) { a.Verdict.Approved = nil }},
		{"requires at least one finding", func(a *link.ImportReviewAnswer) {
			a.Verdict.Approved = proto.Bool(false)
			a.Verdict.Notes = []string{"A baseline failure."}
		}},
		{"cannot include findings", func(a *link.ImportReviewAnswer) {
			a.Verdict.Findings = []*link.ImportReviewFinding{{Output: "guide", Key: "open", Detail: "Broken command."}}
		}},
	} {
		bad := proto.CloneOf(answer)
		tt.edit(bad)
		check(bad, tt.problem)
	}
	answer.Verdict.Approved = nil
	answer.Verdict.Checks = nil
	answer.Verdict.Unavailable = "Preview unavailable."
	check(answer, "")
	answer.Verdict.Unavailable = ""
	answer.Verdict.Approved = proto.Bool(false)
	const detail = "Wrong command.\nUse the pattern \\d+ under C:\\src."
	answer.Verdict.Findings = []*link.ImportReviewFinding{{Output: "guide", Key: "example", Detail: detail}}
	answer.Verdict.Notes = []string{"The baseline already fails."}
	answer.ObservedPreviews = nil
	check(answer, "")
	answer.Verdict.Findings[0].Output = setupFile
	check(answer, "guide")
	answer.Verdict.Findings[0].Output = "guide"
	answer.Verdict.Findings[0].Key = " bad"
	check(answer, "surrounding spaces or control characters")
	answer.Verdict.Findings[0].Key = "example"
	answer.Stopped = true
	held, err := interruptedReview(&link.ImportReviewRequest{InterruptedReview: pending, InterruptedAnswers: []*link.ImportReviewAnswer{answer}}, c.Project)
	if err != nil || len(held.Findings) != 1 || held.Findings[0].Detail != detail || !held.rejected() {
		t.Fatal(held.Findings, err)
	}
}

func TestIntegrationVerdictRequiresSetupAndEachAssignedCheck(t *testing.T) {
	a := ReviewAssignment{ID: "flow", Commit: "tip", Candidate: "manifest", Flow: true, Area: flowArea}
	v := &link.SubmitImportReviewRequest{Assignment: a.ID, Commit: a.Commit, Candidate: a.Candidate, Approved: proto.Bool(true)}
	for i := 0; i < 24; i++ {
		key := "screen-" + string(rune('a'+i))
		a.Outputs = append(a.Outputs, ReviewOutput{ID: key})
		v.Checks = append(v.Checks, &link.ImportReviewCheck{Output: key, Detail: "Checked " + key + " against its saved report. " + strings.Repeat("x", 3000)})
	}
	answer := &link.ImportReviewAnswer{Assignment: a.ID, Reviewer: "reviewer", Verdict: v}
	if _, err := evaluateAnswer(a, answer); err == nil || !strings.Contains(err.Error(), setupFile) {
		t.Fatal("missing integration check", err)
	}
	v.Checks = append(v.Checks, &link.ImportReviewCheck{Output: setupFile, Detail: "Walked each entry in " + setupFile + "."})
	if result, err := evaluateAnswer(a, answer); err != nil || !result.Approved || len(result.Checks) != 25 {
		t.Fatal("large complete review refused", err)
	}
}
