package app

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"google.golang.org/protobuf/proto"
)

// Simulate a runner with two findings and one other independent assignment.
// The response bytes are opaque to the server.
func (r *importRunner) overrideReply(req *link.ImportReviewRequest, p *link.ImportReviewProgress) bool {
	if len(req.Answers) == 2 && req.Answers[1].Text == "two findings" {
		if req.Answers[0].Text == "repaired" || req.Answers[0].Text == "stopped" {
			p.Repairs = []*link.ImportRepairAssignment{{Id: "repair", Area: "sources", Outputs: []string{"guide"}, Brief: "Repair the guide."}}
		}
		p.Problem = "Two findings remain."
		p.Summaries = []*link.ImportReviewSummary{
			{AssignmentId: "sources", Area: "sources", WorkerId: req.Answers[1].Reviewer, FindingIds: []string{"first", "second"}, Findings: []string{"First gap.", "Second gap."}},
			{AssignmentId: "integration", Area: "integration", WorkerId: req.Answers[0].Reviewer, Approved: req.Answers[0].Text != "missing"},
		}
	} else if len(req.Overrides) > 0 || len(req.Answers) == 1 && req.Answers[0].Assignment == "replacement" {
		if p.Commit == strings.Repeat("e", 40) {
			p.Manifest = strings.Repeat("b", 64)
		}
		var saved link.ImportReviewProgress
		if proto.Unmarshal(req.PreviousReview, &saved) != nil || len(saved.Summaries) != 2 {
			r.t.Error("the runner did not receive the saved rejection")
			return true
		}
		p.Summaries = saved.Summaries
		a, b := p.Summaries[0], p.Summaries[1]
		if len(saved.Repairs) > 0 && req.ReviseRepairs && len(req.Overrides) < 2 {
			r.t.Fatal("missing owner decisions")
		}
		if saved.Manifest != p.Manifest {
			p.Problem = "Two findings remain."
			b.Approved = false
			p.Review, _ = proto.Marshal(p)
			return true
		}
		if len(req.Answers) > 0 {
			if len(req.Answers) != 1 || req.Answers[0].Assignment != "replacement" || !a.Overridden {
				r.t.Error("a replacement replayed an earlier answer")
				return true
			}
			b.AssignmentId, b.WorkerId, b.Approved = "replacement", req.Answers[0].Reviewer, true
		}
		for _, o := range req.Overrides {
			if o.Manifest != p.Manifest {
				continue
			}
			if o.AssignmentId != "sources" || len(req.Answers) > 0 {
				r.t.Error("the decision applied to the wrong receipt")
			}
			if len(a.FindingIds) > 0 && o.FindingId == a.FindingIds[0] {
				a.FindingIds, a.Findings = a.FindingIds[1:], a.Findings[1:]
			}
		}
		a.Overridden = len(a.Findings) == 0
		switch {
		case !a.Overridden:
			p.Problem = "Second gap."
		case !b.Approved:
			p.Assignments = []*link.ImportReviewAssignment{{Area: "integration", Reviewer: "integration", Id: "replacement", Brief: "Check integration at " + p.Commit}}
		default:
			p.Verdict = strings.Repeat("c", 64)
		}
	} else {
		return false
	}
	p.Review, _ = proto.Marshal(p)
	return true
}

func TestImportFindingOverride(t *testing.T) {
	for _, other := range []string{"approved", "missing", "revised", "repaired", "stopped"} {
		t.Run(other, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				i.requestReview()
				starts, rejected := i.startCandidateBatch(2)
				msg := &web.OverrideImportFindingRequest{ProjectId: i.project, Manifest: strings.Repeat("a", 64), AssignmentId: "sources", FindingId: "first", Reason: "Accepted exception"}
				deny := func(code connect.Code, edit func(*web.OverrideImportFindingRequest)) {
					t.Helper()
					m := proto.Clone(msg).(*web.OverrideImportFindingRequest)
					if edit != nil {
						edit(m)
					}
					_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(m, i.key()))
					if connect.CodeOf(err) != code {
						t.Fatalf("expected %v, got %v", code, err)
					}
				}
				deny(connect.CodeFailedPrecondition, nil)
				for _, start := range starts {
					var area string
					i.read("SELECT area FROM import_review_workers WHERE worker_id=$1", []any{start.GetStartAgent().AgentId}, &area)
					if area == "sources" {
						i.answerCandidate(start, "two findings")
					} else {
						i.answerCandidate(start, other)
					}
				}
				i.requestReview()
				if other == "repaired" || other == "stopped" {
					if n := i.working(); n != 1 {
						t.Fatal("expected one isolated builder", n)
					}
					builder := i.startRepair(rejected)
					if other == "stopped" {
						id := builder.GetStartAgent().AgentId
						agents := lgtmv1connect.NewAgentServiceClient(i.f.http, i.f.cfg.PublicURL)
						_, err := agents.StopAgent(t.Context(), projectRequest(&web.StopAgentRequest{AgentId: id}, i.key()))
						sqliteCheck(t, err)
						i.event(&link.Event{Report: &link.Event_AgentEnded{AgentEnded: &link.AgentEnded{AgentId: id, StartId: builder.Id, RunId: i.machine.RunID, Reason: link.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED}}})
					} else {
						i.answerCandidate(builder, "The reviewer named an excluded control. No files needed edits.")
					}
				}
				progress := func() *web.GetImportProgressResponse {
					t.Helper()
					got, err := i.work.GetImportProgress(t.Context(), connect.NewRequest(&web.GetImportProgressRequest{ProjectId: i.project}))
					sqliteCheck(t, err)
					return got.Msg
				}
				before := progress()
				if before.ReviewManifest != msg.Manifest || !before.ReviewBlocked || before.ReviewRetryable != (other == "stopped") || len(before.Reviews) != 2 || len(before.Reviews[1].FindingIds) != 2 {
					t.Fatal(before)
				}
				guest := lgtmv1connect.NewWorkServiceClient(&http.Client{Transport: w.http.Transport}, w.cfg.PublicURL)
				if _, err := guest.OverrideImportFinding(t.Context(), projectRequest(msg, i.key())); connect.CodeOf(err) != connect.CodeUnauthenticated {
					t.Fatal(err)
				}
				deny(connect.CodeInvalidArgument, func(m *web.OverrideImportFindingRequest) { m.Reason = " " })
				deny(connect.CodeInvalidArgument, func(m *web.OverrideImportFindingRequest) { m.Reason = strings.Repeat("é", 501) })
				deny(connect.CodeFailedPrecondition, func(m *web.OverrideImportFindingRequest) { m.Manifest = "stale" })
				deny(connect.CodeFailedPrecondition, func(m *web.OverrideImportFindingRequest) { m.AssignmentId = "integration" })
				deny(connect.CodeFailedPrecondition, func(m *web.OverrideImportFindingRequest) { m.FindingId = "unknown" })
				key := i.key()
				for range 2 {
					_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(msg, key))
					sqliteCheck(t, err)
				}
				deny(connect.CodeFailedPrecondition, nil)
				i.stage("import")
				if other == "approved" {
					for n := 0; n < 10 && i.rest(i.lead); n++ {
					}
				}
				saved := progress()
				if !saved.ReviewBlocked || !saved.ReviewRetryable || len(saved.FindingOverrides) != 1 || len(saved.Reviews[1].FindingIds) != 2 {
					t.Fatal(saved)
				}
				audit := saved.FindingOverrides[0]
				if audit.Finding != "First gap." || audit.Reason != msg.Reason || audit.RecordedAt == nil || audit.AssignmentId != msg.AssignmentId || audit.Manifest != msg.Manifest || audit.FindingId != msg.FindingId {
					t.Fatal(audit)
				}
				retry := func() {
					t.Helper()
					_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
					sqliteCheck(t, err)
				}
				if other == "stopped" {
					msg.FindingId = "second"
					_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(msg, i.key()))
					sqliteCheck(t, err)
					retry()
					if i.working() != 0 {
						t.Fatal("an owner override restarted a stopped repair")
					}
					i.stage("handover")
					return
				}
				audits := 2
				if other == "revised" {
					// A new commit carrying the same work receives the earlier
					// findings with their original reviewer, but no waiver.
					i.checkouts.mu.Lock()
					i.checkouts.work.Head = strings.Repeat("e", 40)
					i.checkouts.mu.Unlock()
					retry()
					revised := progress()
					if revised.ReviewManifest == msg.Manifest || revised.ReviewRetryable || len(revised.Reviews) != 2 || len(revised.Reviews[0].Findings) != 2 || revised.Reviews[0].ReviewerId != before.Reviews[1].ReviewerId {
						t.Fatal(revised)
					}
					deny(connect.CodeFailedPrecondition, nil)
					msg.Manifest = revised.ReviewManifest
					_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(msg, i.key()))
					sqliteCheck(t, err)
					audits++
				}
				retry()
				i.stage("import")
				remaining := progress()
				index := 1
				if other == "revised" {
					index = 0
				}
				if !remaining.ReviewBlocked || remaining.ReviewRetryable || len(remaining.Reviews) != 2 || len(remaining.Reviews[index].FindingIds) != 1 || remaining.Reviews[index].FindingIds[0] != "second" {
					t.Fatal(remaining)
				}
				deny(connect.CodeFailedPrecondition, nil)
				msg.FindingId = "second"
				_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(msg, i.key()))
				sqliteCheck(t, err)
				retry()
				expected := 2
				if other != "approved" && other != "repaired" {
					expected++
					replacement, tip := i.startCandidateBatch(1)
					i.answerCandidate(replacement[0], "Checked "+tip)
					retry()
				}
				i.stage("handover")
				done := progress()
				if done.ReviewBlocked || done.ReviewRetryable || len(done.FindingOverrides) != audits || len(done.Reviews) != 2 {
					t.Fatal(done)
				}
				var waived bool
				for _, a := range done.Reviews {
					if a.AssignmentId == "sources" {
						waived = a.Overridden && a.State == "done" && a.ReviewerId == before.Reviews[1].ReviewerId
					}
				}
				if !waived {
					t.Fatal("lost the original reviewer or override", done)
				}
				var count int
				i.read("SELECT count(*) FROM agents WHERE project_id=$1 AND role='reviewer'", []any{i.project}, &count)
				if count != expected {
					t.Fatalf("started %d reviewers, expected %d", count, expected)
				}
				deny(connect.CodeFailedPrecondition, nil)
			})
		})
	}
}
