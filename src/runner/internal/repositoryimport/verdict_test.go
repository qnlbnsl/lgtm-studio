package repositoryimport

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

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
	call := func(answer *link.ImportReviewAnswer, previous []byte) (*link.ImportReviewProgress, error) {
		t.Helper()
		data, err := proto.Marshal(&link.ImportReviewRequest{Commit: c.Commit, PreviousReview: previous, CheckAnswer: answer})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		op := &link.ImportOperation{ProjectId: c.Project, SourceCommit: c.Source, ScopeRevision: c.Scope, InventorySize: uint64(len(data)), InventorySha256: sum[:], LeaseGeneration: 1, CheckoutGeneration: 1, Version: importlimits.PlanVersion, AssignmentId: "owner", RunnerId: "runner", AttemptId: "attempt", OperationId: "check", ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli(), Review: true}
		// No working tree or repository is available during submission.
		data, err = ReviewExchange(t.Context(), nil, op, data)
		if err != nil {
			return nil, err
		}
		out := new(link.ImportReviewProgress)
		return out, proto.Unmarshal(data, out)
	}
	check := func(answer *link.ImportReviewAnswer, problem string) {
		t.Helper()
		out, err := call(answer, pending)
		if err != nil || out.Manifest != c.Digest || out.Commit != c.Commit || out.Verdict != "" || len(out.Assignments) != 0 || len(out.Review) != 0 ||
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
