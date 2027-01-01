package repositoryimport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

func TestCandidateReviewExchange(t *testing.T) {
	repo, setup, spec := candidateRepo(t)
	c, err := CommitCandidate(t.Context(), repo, setup, spec)
	if err != nil {
		t.Fatal(err)
	}
	req := &link.ImportReviewRequest{Commit: c.Commit, Reviewers: []string{"review-a", "review-b"}, Authors: []string{"lead"}}
	for _, o := range c.Outputs {
		req.Outputs = append(req.Outputs, &link.ImportReviewOutput{Id: o.ID, Area: o.Area, Files: o.Files, Evidence: o.Evidence, Omission: o.Omission})
	}
	run := func() *link.ImportReviewProgress {
		t.Helper()
		data, err := proto.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		op := &link.ImportOperation{ProjectId: c.Project, SourceCommit: c.Source, ScopeRevision: c.Scope, InventorySize: uint64(len(data)), InventorySha256: sum[:], LeaseGeneration: 1, CheckoutGeneration: 1, Version: importlimits.PlanVersion, AssignmentId: "owner", RunnerId: "runner", AttemptId: "attempt", OperationId: "review", ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli(), Review: true}
		raw, err := ReviewExchange(t.Context(), repo, op, data)
		if err != nil {
			t.Fatal(err)
		}
		progress := new(link.ImportReviewProgress)
		if err := proto.Unmarshal(raw, progress); err != nil {
			t.Fatal(err)
		}
		return progress
	}
	first := run()
	if len(first.Assignments) != 4 || first.Manifest == "" || first.Verdict != "" {
		t.Fatal(first)
	}
	for i, a := range first.Assignments {
		req.Answers = append(req.Answers, &link.ImportReviewAnswer{Assignment: a.Id, Reviewer: fmt.Sprint("agent-", i), Text: "Looks good"})
	}
	if failed := run(); failed.Verdict != "" || failed.Problem == "" {
		t.Fatal("accepted a blanket approval")
	}
	for i, a := range first.Assignments {
		checks := map[string]string{}
		for _, o := range c.Outputs {
			if a.Area == flowArea || a.Area == o.Area {
				checks[o.ID] = "Verified " + o.ID + " in the saved import against the evidence."
			}
		}
		if a.Area == flowArea {
			checks[setupFile] = "Compared .lgtm/studio.json with the delivered tree."
		}
		text, _ := json.Marshal(reviewAnswer{Commit: c.Commit, Candidate: first.Manifest, Assignment: a.Id, Checks: checks, Approved: true})
		req.Answers[i].Text = string(text)
	}
	original := req.Answers[0].Text
	var blanket reviewAnswer
	if err := json.Unmarshal([]byte(original), &blanket); err != nil {
		t.Fatal(err)
	}
	for key := range blanket.Checks {
		blanket.Checks[key] = "Looks good"
	}
	raw, _ := json.Marshal(blanket)
	req.Answers[0].Text = string(raw)
	if retry := run(); retry.Verdict != "" || len(retry.Assignments) != 1 || retry.Assignments[0].Id != req.Answers[0].Assignment {
		t.Fatal("a blanket answer should reopen only that assignment", retry.Problem)
	}
	req.Answers[0].Text = original
	req.Answers[0].Reviewer = "lead"
	if run().Verdict != "" {
		t.Fatal("self approval")
	}
	req.Answers[0].Reviewer = "agent-0"
	approved := run()
	if approved.Verdict == "" || len(approved.Review) == 0 || !proto.Equal(approved, run()) {
		t.Fatal("missing stable verdict", approved.Problem)
	}
	req.Outputs[1].Evidence["read"] = "different"
	if run().Verdict != "" {
		t.Fatal("stale approval survived changed evidence")
	}
}

func TestReviewBriefCompactsAssetInventory(t *testing.T) {
	output := ReviewOutput{ID: "drawing", Area: "interface", Evidence: map[string]string{"assets": "checked"}}
	for i := range 1024 {
		output.Files = append(output.Files, fmt.Sprintf("design/views/checkout/screen-%04d.png", i))
	}
	a := ReviewAssignment{ID: "a", Commit: "commit", Candidate: "candidate", Flow: true, Outputs: []ReviewOutput{output}}
	digest := manifestDigest(a)
	brief, _, err := reviewBrief(a)
	if err != nil || len(brief) > 32768 || !strings.Contains(brief, "1024") || !strings.Contains(brief, manifestDigest(output.Files)) || !strings.Contains(brief, output.Files[0]) || !strings.Contains(brief, "checked") || digest != manifestDigest(a) {
		t.Fatalf("Unusable brief (%d bytes), or changed manifest: %v", len(brief), err)
	}
}

func TestReviewBriefPagesLongEvidence(t *testing.T) {
	a := ReviewAssignment{ID: "a", Commit: "commit", Candidate: "candidate", Flow: true}
	for i := range 90 {
		a.Outputs = append(a.Outputs, ReviewOutput{ID: "empty-" + manifestDigest(i), Area: "scope", Evidence: map[string]string{"empty interface": strings.Repeat("a", 256), "reason": strings.Repeat("b", 256), "source": strings.Repeat("c", 40), "receipt": manifestDigest(i)}})
	}
	brief, pages, err := reviewBrief(a)
	if err != nil || len(brief) > 32768 || !strings.Contains(brief, "review_evidence") || !strings.Contains(brief, fmt.Sprintf("%x", sha256.Sum256(pages))) {
		t.Fatalf("review could not be dispatched with long evidence: %v", err)
	}
	var data struct {
		Assignment, Candidate string
		Outputs               []ReviewOutput
	}
	if json.Unmarshal(pages, &data) != nil || data.Assignment != a.ID || data.Candidate != a.Candidate || len(data.Outputs) != len(a.Outputs) {
		t.Fatal("missing paged evidence")
	}
	for i, o := range a.Outputs {
		if data.Outputs[i].ID != o.ID || manifestDigest(data.Outputs[i].Evidence) != manifestDigest(o.Evidence) {
			t.Fatal("lost evidence", i)
		}
	}
}

func TestInterfaceApprovalRequiresAuthenticatedPreviewObservations(t *testing.T) {
	a := ReviewAssignment{ID: "work", Candidate: "candidate", Commit: "tip", Area: "interface", Previews: []string{"home.html", "orders.html"}, Outputs: []ReviewOutput{{ID: "drawing"}}}
	raw, _ := json.Marshal(reviewAnswer{Commit: a.Commit, Candidate: a.Candidate, Assignment: a.ID, Approved: true, Checks: map[string]string{"drawing": "Checked drawing in both previews."}})
	answer := &link.ImportReviewAnswer{Text: string(raw), Reviewer: "worker"}
	for _, observed := range [][]string{nil, {"home.html", "home.html"}, {"orders.html", "unrelated.html"}} {
		answer.ObservedPreviews = observed
		if _, err := evaluateAnswer(a, answer); err == nil {
			t.Fatal("accepted incomplete observation coverage", observed)
		}
	}
	answer.ObservedPreviews = []string{"orders.html", "home.html"}
	if _, err := evaluateAnswer(a, answer); err != nil {
		t.Fatal(err)
	}
}

func TestReviewFixBindsTheActualProposal(t *testing.T) {
	a := ReviewAssignment{ID: "work", Candidate: "candidate", Commit: "tip"}
	for _, proposal := range []string{"", strings.Repeat("a", 4097), "Replace the stale command with npm test."} {
		raw, _ := json.Marshal(reviewAnswer{Commit: a.Commit, Candidate: a.Candidate, Assignment: a.ID, Fixes: []ReviewFix{{Output: "guide", Target: "example", Proposal: proposal, Digest: "untrusted"}}})
		result, err := evaluateAnswer(a, &link.ImportReviewAnswer{Text: string(raw), Reviewer: "worker"})
		if !utf8Text(proposal) {
			if err == nil {
				t.Fatal("accepted an empty or unbounded fix")
			}
			continue
		}
		if err != nil || len(result.Fixes) != 1 || result.Fixes[0].Proposal != proposal || result.Fixes[0].Digest != proposalDigest(proposal) {
			t.Fatal(result, err)
		}
	}
}
