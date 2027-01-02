package app

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestImportReviewerRetryLimit(t *testing.T) {
	for _, outcome := range []string{"unavailable", "malformed"} {
		t.Run(outcome, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				i.requestReview()
				starts, tip := i.startCandidateBatch(2)
				worker := starts[0].GetStartAgent().AgentId
				reply := i.tool(i.lead, &link.CallToolRequest{Tool: &link.CallToolRequest_StopWorker{StopWorker: &link.StopWorkerRequest{WorkerId: worker}}})
				if reply.GetRefusal().GetKind() != link.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || !strings.Contains(reply.GetRefusal().Sentence, "owner") {
					t.Fatal("the lead could interrupt an independent review", reply)
				}
				i.answerCandidate(starts[1], "Checked "+tip)
				count := func() int {
					var n int
					i.read("SELECT count(*) FROM agents WHERE project_id=$1 AND role='reviewer'", []any{i.project}, &n)
					return n
				}
				i.answerCandidate(starts[0], outcome)
				i.requestReview()
				want := 2
				if outcome == "malformed" {
					want++ // The one automatic retry.
					next, _ := i.startCandidateBatch(1)
					i.answerCandidate(next[0], outcome)
					i.requestReview()
				}
				for range 2 {
					if got := count(); got != want {
						t.Fatalf("expected %d reviewers before explicit retry, got %d", want, got)
					}
					i.requestReview()
					next, _ := i.startCandidateBatch(1)
					want++
					i.answerCandidate(next[0], outcome)
					i.requestReview()
				}
				held := func() {
					t.Helper()
					for range 3 {
						i.requestReview()
					}
					var problem, notice string
					var retained bool
					i.read(`SELECT problem,last_wait,EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$2 AND answer IS NOT NULL)
 FROM import_candidate_reviews WHERE project_id=$1`, []any{i.project, starts[1].GetStartAgent().AgentId}, &problem, &notice, &retained)
					if got := count(); got != want || !retained || notice != problem || !strings.Contains(problem, "Only the owner") {
						t.Fatalf("owner hold failed after %d of %d reviewers, kept approval %t, problem %q", got, want, retained, problem)
					}
				}
				owner := func() *link.Command {
					t.Helper()
					_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
					sqliteCheck(t, err)
					want++
					next, _ := i.startCandidateBatch(1)
					return next[0]
				}
				held()
				i.answerCandidate(owner(), outcome)
				i.requestReview()
				held()
				i.answerCandidate(owner(), "Checked "+tip)
				i.requestReview()
				i.stage("handover")
			})
		})
	}
}
