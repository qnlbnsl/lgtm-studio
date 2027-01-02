package repositoryimport

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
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
	if failed := run(); failed.Verdict != "" || !strings.Contains(failed.Problem, "JSON") {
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
	req.PreviousReview = first.Review
	if len(first.Review) == 0 || run().Verdict == "" {
		t.Fatal("pending assignments must survive the round trip")
	}
	original := req.Answers[0].Text
	req.Answers[0].Stopped = true
	if p := run(); !p.ExplicitRetryRequired || len(p.Assignments) != 1 || p.Verdict != "" {
		t.Fatal("a stopped reply approved a candidate")
	}
	req.Answers[0].Stopped = false
	var unavailable reviewAnswer
	json.Unmarshal([]byte(original), &unavailable)
	unavailable.Unavailable = "Preview service offline"
	unavailable.Notes = []string{"Baseline already fails"}
	msg, _ := json.Marshal(unavailable)
	req.Answers[0].Text = string(msg)
	if p := run(); !p.ExplicitRetryRequired || len(p.Assignments) != 1 || p.Verdict != "" || !strings.Contains(p.Problem, unavailable.Unavailable) {
		t.Fatal("unavailable input must wait", p.Problem)
	}
	unavailable.Unavailable = ""
	msg, _ = json.Marshal(unavailable)
	req.Answers[0].Text = string(msg)
	if p := run(); p.Verdict == "" || len(p.Summaries[0].Notes) != 1 {
		t.Fatal("lost a nonblocking note", p.Problem)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(original), &fields); err != nil {
		t.Fatal(err)
	}
	fields["Notes"] = "The guide names the wrong command."
	fields["Unavailable"] = false
	fields["Findings"] = []string{"None"}
	msg, _ = json.Marshal(fields)
	req.Answers[0].Text = string(msg)
	if p := run(); p.Verdict == "" || len(p.Assignments) > 0 || p.ExplicitRetryRequired {
		t.Fatal("optional fields forced another review", p.Problem)
	}
	fields["Approved"] = false
	msg, _ = json.Marshal(fields)
	req.Answers[0].Text = string(msg)
	if p := run(); p.Verdict != "" || len(p.Assignments) > 0 || !strings.Contains(p.Problem, "wrong command") {
		t.Fatal("negative vote was lost", p.Problem)
	}
	req.PreviousReview = nil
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
	if len(approved.Summaries) != len(req.Answers) || approved.Verdict == "" || len(approved.Review) == 0 || !proto.Equal(approved, run()) {
		t.Fatal("missing stable verdict", approved.Problem)
	}
	previous := req.Outputs[1].Evidence["read"]
	req.Outputs[1].Evidence["read"] = "different"
	if run().Verdict != "" {
		t.Fatal("stale approval survived changed evidence")
	}
	req.Outputs[1].Evidence["read"] = previous
	// One bad reply cannot discard a different assignment's valid rejection.
	var rejection reviewAnswer
	if err := json.Unmarshal([]byte(req.Answers[0].Text), &rejection); err != nil {
		t.Fatal(err)
	}
	for _, o := range c.Outputs {
		if o.Area == first.Assignments[0].Area || first.Assignments[0].Area == flowArea {
			rejection.Findings = []ReviewFinding{{o.ID, "open", "Wrong command"}}
			break
		}
	}
	t.Run("owner decisions", func(t *testing.T) {
		initial := req
		req = proto.Clone(initial).(*link.ImportReviewRequest)
		defer func() { req = initial }()
		msg := rejection
		f := rejection.Findings[0]
		msg.Findings = []ReviewFinding{f, {f.Output, f.Key, "Wrong file"}, f}
		msg.Fixes = []ReviewFix{{Output: f.Output, Target: "example", Proposal: "Replace the example."}}
		body, _ := json.Marshal(msg)
		req.Answers[0].Text = string(body)
		blocked := run()
		summary := blocked.Summaries[0]
		if len(summary.Findings) != 2 || len(summary.FindingIds) != 2 || summary.FindingIds[0] == summary.FindingIds[1] || summary.Area != first.Assignments[0].Area || summary.WorkerId != req.Answers[0].Reviewer {
			t.Fatal("missing distinct, identified findings", summary)
		}
		decision := func(i int) *link.ImportReviewOverride {
			return &link.ImportReviewOverride{Manifest: blocked.Manifest, AssignmentId: summary.AssignmentId, FindingId: summary.FindingIds[i]}
		}
		req.PreviousReview = blocked.Review
		req.Answers = nil
		wrongManifest, wrongAssignment, wrongFinding := decision(0), decision(0), decision(0)
		wrongManifest.Manifest = "another"
		wrongAssignment.AssignmentId = first.Assignments[1].Id
		wrongFinding.FindingId = "not a finding"
		req.Overrides = []*link.ImportReviewOverride{wrongManifest, wrongAssignment, wrongFinding}
		if got := run(); !proto.Equal(got, blocked) {
			t.Fatal("a stale decision changed the review", got.Problem)
		}
		req.Overrides = []*link.ImportReviewOverride{decision(0), decision(0)}
		partial := run()
		summary2 := partial.Summaries[0]
		if partial.Verdict != "" || len(partial.Assignments) > 0 || summary2.Approved || summary2.Overridden || len(summary2.FindingIds) != 1 || summary2.FindingIds[0] != summary.FindingIds[1] || strings.Contains(partial.Problem, "Wrong command") || !strings.Contains(partial.Problem, "Wrong file") {
			t.Fatal("a partial decision lost the remaining objection", partial.Problem)
		}
		req.PreviousReview = partial.Review
		req.Overrides = []*link.ImportReviewOverride{decision(1)}
		waived := run()
		var journal Review
		if waived.Verdict == "" || waived.Problem != "" || len(waived.Assignments) > 0 || waived.Summaries[0].Approved || !waived.Summaries[0].Overridden || len(waived.Summaries[0].Fixes) != 0 || json.Unmarshal(waived.Review, &journal) != nil || !journal.Approved(journal.Candidate) || len(journal.Assignments[0].Result.Findings) != 3 {
			t.Fatal("lost the owner verdict or original rejection", waived.Problem)
		}
		req.PreviousReview = waived.Review
		req.Authors = append(req.Authors, "another")
		req.Overrides = []*link.ImportReviewOverride{decision(0), decision(1)}
		reappeared := run()
		if reappeared.Manifest == waived.Manifest || reappeared.Verdict != "" || len(reappeared.Assignments) != 0 ||
			!proto.Equal(reappeared.Summaries[len(reappeared.Summaries)-1], summary) {
			t.Fatal("the waiver followed an author change", reappeared.Problem)
		}
		req.PreviousReview = reappeared.Review
		for _, override := range req.Overrides {
			override.Manifest = reappeared.Manifest
		}
		if now := run(); now.Verdict != "" || len(now.Assignments) == 0 || !now.Summaries[len(now.Summaries)-1].Overridden {
			t.Fatal("the new owner decision did not release the fresh checks", now.Problem)
		}
		req.Authors = req.Authors[:1]
		req.PreviousReview = waived.Review
		req.Outputs[1].Evidence["read"] = "different"
		if next := run(); next.Verdict != "" || len(next.Assignments) == 0 {
			t.Fatal("waiver escaped its manifest", next.Problem)
		}
	})
	raw, _ = json.Marshal(rejection)
	req.Answers[0].Text = string(raw)
	originalSecond := req.Answers[1].Text
	req.Answers[1].Text = "No verdict"
	saved := req.Answers
	req.InterruptedReview = first.Review
	req.InterruptedAnswers = saved[:1]
	req.Answers = nil
	req.Authors = append(req.Authors, "additional")
	p := run()
	if p.Verdict != "" || len(p.Assignments) != 0 || !strings.Contains(p.Problem, "Wrong command") || len(p.Summaries) != 1 || len(p.Summaries[0].FindingIds) != 1 || p.Manifest == first.Manifest {
		t.Fatal("lost interrupted finding", p.Problem)
	}
	req.PreviousReview = p.Review
	req.InterruptedReview = nil
	req.InterruptedAnswers = nil
	decision := &link.ImportReviewOverride{Manifest: first.Manifest, AssignmentId: p.Summaries[0].AssignmentId, FindingId: p.Summaries[0].FindingIds[0]}
	req.Overrides = []*link.ImportReviewOverride{decision}
	if stale := run(); !proto.Equal(stale, p) {
		t.Fatal("used a waiver from another manifest", stale.Problem)
	}
	decision.Manifest = p.Manifest
	if reopened := run(); reopened.Verdict != "" || len(reopened.Assignments) == 0 || !reopened.Summaries[0].Overridden {
		t.Fatal("the interrupted review must still complete", reopened.Problem)
	}
	req.PreviousReview = nil
	req.Overrides = nil
	req.Authors = req.Authors[:1]
	req.Answers = saved
	req.InterruptedReview = nil
	req.InterruptedAnswers = nil
	req.Answers[0].Stopped = true
	blocked := run()
	if len(blocked.Review) == 0 || !strings.Contains(blocked.Problem, "Wrong command") || len(blocked.Assignments) > 0 {
		t.Fatal("partial review lost findings", blocked.Problem)
	}
	req.Answers = nil
	req.PreviousReview = blocked.Review
	req.Overrides = []*link.ImportReviewOverride{{Manifest: blocked.Manifest, AssignmentId: blocked.Summaries[0].AssignmentId, FindingId: blocked.Summaries[0].FindingIds[0]}}
	missing := run()
	if missing.Verdict != "" || len(missing.Assignments) != 1 || missing.Assignments[0].Area != first.Assignments[1].Area || missing.Assignments[0].Id == first.Assignments[1].Id || !missing.Summaries[0].Overridden {
		t.Fatal("waiving a finding bypassed the missing independent answer", missing.Problem)
	}
	req.Overrides = nil
	var completion reviewAnswer
	if err := json.Unmarshal([]byte(originalSecond), &completion); err != nil {
		t.Fatal(err)
	}
	completion.Assignment = missing.Assignments[0].Id
	body, _ := json.Marshal(completion)
	req.PreviousReview = missing.Review
	req.Answers = []*link.ImportReviewAnswer{{Reviewer: blocked.Summaries[0].WorkerId, Assignment: completion.Assignment, Text: string(body)}}
	if run().Verdict != "" {
		t.Fatal("the waived reviewer also completed the missing check")
	}
	req.Answers[0].Reviewer = "new-reviewer"
	if complete := run(); complete.Verdict == "" || !complete.Summaries[0].Overridden {
		t.Fatal("the independent approval did not complete the review", complete.Problem)
	}
	req.Answers = nil
	req.PreviousReview = blocked.Review
	req.Authors = append(req.Authors, "another")
	if held := run(); held.Verdict != "" || len(held.Assignments) != 0 || !strings.Contains(held.Problem, "Wrong command") {
		t.Fatal("reopened unchanged work", held.Problem)
	}

	// A repair needs a fresh answer. The previous finding is a recheck,
	// not a new rejection by an interrupted reviewer.
	req.Outputs[1].Evidence["read"] = "corrected"
	pending := run()
	if len(pending.Assignments) == 0 {
		t.Fatal("repair did not reopen assignments", pending.Problem)
	}
	for i, a := range pending.Assignments {
		req.Answers = append(req.Answers, &link.ImportReviewAnswer{Reviewer: fmt.Sprint("worker-", i), Assignment: a.Id, Text: "Interrupted"})
	}
	if interrupted := run(); len(interrupted.Assignments) == 0 || len(interrupted.Review) > 0 {
		t.Fatal("treated an unanswered recheck as a rejection", interrupted.Problem)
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

func TestReviewerFinalAnswer(t *testing.T) {
	a := ReviewAssignment{ID: "a", Commit: "c", Candidate: "m", Reviewer: "r", Area: "sources", Outputs: []ReviewOutput{{ID: "guide", Area: "sources"}}}
	reply := reviewAnswer{Commit: "c", Candidate: "m", Assignment: "a", Approved: true, Checks: map[string]string{"guide": `Reviewed guide {"example": "}"}. `}}
	raw, _ := json.Marshal(reply)
	good := string(raw)
	run := func(text string) (ReviewResult, error) {
		return evaluateAnswer(a, &link.ImportReviewAnswer{Reviewer: "w", Text: text})
	}
	for _, text := range []string{good, "Looking at {source}.\n" + good, "Earlier {}\n```json\n" + good + "\n```"} {
		if r, err := run(text); err != nil || !r.Approved {
			t.Error(text, err)
		}
	}
	for _, text := range []string{good + "\n{}", good + "\n{", good + "\nI withdraw this.", `{"example":` + good + `}`, "[" + good + "]", `{"example":` + good} {
		if _, err := run(text); err == nil {
			t.Error("accepted a non-final verdict", text)
		}
	}
	for _, msg := range []string{
		`{"Assignment":"a","Candidate":"m","Commit":"c","Findings":{"Output":"guide","Key":"k","Detail":"Wrong"}}`,
		`{"review":{"Assignment":"a","Candidate":"m","Commit":"c","Findings":[{"Output":"guide","Key":"k","Detail":"Wrong"}]}}`,
	} {
		if r, err := run(msg); err != nil || r.Approved || len(r.Findings) != 1 || r.Findings[0].Detail != "Wrong" {
			t.Fatal("dropped a bound rejection", r, err)
		}
	}
	if _, err := run(`{"Assignment":"a","Candidate":"m","Commit":"c","Unavailable":"Offline"} Closing line`); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if r, err := run(`{"Assignment":"a","Candidate":"m","Commit":"c","Findings":[{"Output":"guide.md","Key":"typo","Detail":"wrong"}],"Fixes":[{"Output":"guide.md","Target":"guide.md","Proposal":"change"}]}`); err != nil || len(r.Fixes) != 1 || r.Fixes[0].Output != "guide" {
		t.Fatal("lost remapped proposal", r, err)
	}
	wrapped := `{"review":{"Assignment":"a","Candidate":"m","Commit":"c","Notes":"Baseline","Findings":[{"Output":"guide","Key":"one","Detail":"wrong"}],"Fixes":[{"Output":"guide","Target":"guide","Proposal":"first"}]}}`
	r, err := run(wrapped + "\n" + `{"Assignment":"a","Candidate":"m","Commit":"c","Findings":[{"Output":"guide","Key":"two","Detail":"wrong too"}]}`)
	if err != nil || len(r.Findings) != 2 || len(r.Fixes) != 1 {
		t.Fatal("lost wrapped findings or proposals", r, err)
	}
	if _, err := evaluateAnswer(a, &link.ImportReviewAnswer{Stopped: true, Reviewer: "w", Text: strings.Repeat("x", 65537)}); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	var review Review
	review.Assignments = []ReviewRecord{{Result: &ReviewResult{Findings: []ReviewFinding{{"guide", "typo", "Wrong line"}, {"guide", "typo", "Wrong file"}, {"guide", "typo", "Wrong line"}}}}}
	review.summarize()
	if len(review.Findings) != 2 {
		t.Fatal("collapsed distinct details", review.Findings)
	}
	reply.Findings = []ReviewFinding{{"guide", "typo", "Wrong command"}}
	raw, _ = json.Marshal(reply)
	if r, err := run(string(raw)); err != nil || r.Approved || len(r.Findings) != 1 {
		t.Fatal("lost a finding", r, err)
	}
	for _, output := range []string{"screen", ".lgtm/repository.md", "guide"} {
		reply.Findings = []ReviewFinding{{output, "wrong command", strings.Repeat("修正", 800)}}
		b, _ := json.Marshal(reply)
		for _, tail := range []string{"\nClosing line", "\n```\nOne issue", "\n" + good} {
			r, err := run(string(b) + tail)
			if err != nil || r.Approved || len(r.Findings) != 1 || !utf8Text(r.Findings[0].Detail) || r.Findings[0].Output != "guide" {
				t.Fatalf("lost %s rejection (%v)", output, err)
			}
		}
	}
	reply.Findings = []ReviewFinding{{"guide", "typo", "Wrong command"}}
	reply.Fixes = []ReviewFix{{Output: "guide", Target: "guide", Proposal: strings.Repeat("a", 4097)}}
	raw, _ = json.Marshal(reply)
	if r, err := run(string(raw)); err != nil || r.Approved || len(r.Findings) != 1 || len(r.Fixes) != 0 {
		t.Fatal("an oversized proposal lost its finding", err)
	}
	for _, payload := range []string{`"not a patch"`, `[{"Output":"guide","Proposal":{"text":"edit"}}]`} {
		text := strings.Split(string(raw), `"Fixes":`)[0] + `"Fixes":` + payload + "}"
		if r, err := run(text); err != nil || r.Approved || len(r.Findings) != 1 || len(r.Fixes) > 0 {
			t.Error("malformed proposal erased the rejection", err)
		}
	}

}
