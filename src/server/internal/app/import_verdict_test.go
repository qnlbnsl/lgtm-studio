package app

import (
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func TestImportReviewSendNow(t *testing.T) {
	for _, vote := range []string{"approve", "reject"} {
		t.Run(vote, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				i.requestReview()
				for n := 0; n < 10 && i.rest(i.lead); n++ {
				}
				starts, tip := i.startCandidateBatch(2)
				i.answerCandidate(starts[1], "Checked "+tip)
				current := starts[0]
				id := current.GetStartAgent().AgentId
				agents := lgtmv1connect.NewAgentServiceClient(i.f.http, i.f.cfg.PublicURL)
				_, err := agents.SendMessage(t.Context(), projectRequest(&web.SendMessageRequest{AgentId: id, Text: "Look at the guide too.", SendNow: true}, i.key()))
				sqliteCheck(t, err)
				i.endCandidateTurn(current, 1, link.TurnOutcome_TURN_OUTCOME_CANCELLED)
				var turn uint64
				var closed bool
				i.read("SELECT a.active_turn,w.answer IS NOT NULL OR w.stopped OR w.reminded FROM agents a JOIN import_review_workers w ON w.worker_id=a.id WHERE a.id=$1", []any{id}, &turn, &closed)
				if closed || turn != 2 {
					t.Fatal("superseded turn closed the assignment", turn, closed)
				}
				answer := "Checked " + tip
				if vote == "reject" {
					answer = "many findings"
				}
				if r := i.tool(current, i.candidateCall(current, answer)); r.GetSubmitImportReview() == nil {
					t.Fatal(r)
				}
				i.endCandidateTurn(current, turn, link.TurnOutcome_TURN_OUTCOME_FINISHED)
				var phase string
				i.read("SELECT phase_id FROM project_stages WHERE project_id=$1", []any{i.project}, &phase)
				if vote == "approve" && phase == "import" || vote == "reject" && phase != "import" {
					t.Fatal("wrong phase", phase)
				}
				if vote == "reject" {
					var problem string
					i.read("SELECT problem FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &problem)
					if !strings.Contains(problem, "Resolve independent findings") {
						t.Fatal("lost rejection", problem)
					}
				}
			})
		})
	}
}

func TestImportVerdictIsRecordedDuringCall(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, tip := i.startCandidateBatch(2)
		worker := starts[0]
		if !slices.Contains(worker.GetStartAgent().GetTools(), "submit_import_review") {
			t.Fatal("missing verdict tool", worker.GetStartAgent().GetTools())
		}
		for _, call := range []*link.CallToolRequest{i.candidateCall(starts[1], "many findings"), i.candidateCall(worker, "malformed")} {
			if r := i.tool(worker, call); r.GetRefusal().GetSentence() == "" {
				t.Fatal("missing refusal", r)
			}
		}
		approve := i.candidateCall(worker, "Checked "+tip)
		approve.GetSubmitImportReview().Commit = strings.Repeat("e", 40)
		if r := i.tool(worker, approve); r.GetRefusal() == nil {
			t.Fatal("wrong commit accepted")
		}
		if r := i.tool(worker, i.candidateCall(worker, "many findings")); r.GetSubmitImportReview() == nil {
			t.Fatal(r)
		}
		if r := i.tool(worker, i.candidateCall(worker, "Checked "+tip)); r.GetRefusal() == nil {
			t.Fatal("rejection overwritten")
		}
		var saved string
		i.read("SELECT answer FROM import_review_workers WHERE worker_id=$1", []any{worker.GetStartAgent().AgentId}, &saved)
		if !strings.Contains(saved, "many findings") {
			t.Fatal("missing verdict before turn completion")
		}
	})
}

func TestImportReviewRemindsSameReviewerOnce(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, tip := i.startCandidateBatch(2)
		worker := starts[0]
		id := worker.GetStartAgent().AgentId
		i.endCandidateTurn(worker, 1, link.TurnOutcome_TURN_OUTCOME_FINISHED)
		var turn uint64
		var open bool
		i.read("SELECT a.active_turn,w.answer IS NULL AND w.reminded FROM agents a JOIN import_review_workers w ON w.worker_id=a.id WHERE a.id=$1", []any{id}, &turn, &open)
		if !open || turn != 2 {
			t.Fatal("missing reminder", turn, open)
		}
		if r := i.tool(worker, i.candidateCall(worker, "Checked "+tip)); r.GetSubmitImportReview() == nil {
			t.Fatal(r)
		}
		i.endCandidateTurn(worker, turn, link.TurnOutcome_TURN_OUTCOME_FINISHED)
		i.answerCandidate(starts[1], "Checked "+tip)
		i.requestReview()
		i.stage("handover")
	})
}

func TestImportVerdictContinuesOnUsageExhaustion(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		for n := 0; n < 10 && i.rest(i.lead); n++ {
		}
		starts, tip := i.startCandidateBatch(2)
		i.answerCandidate(starts[1], "Checked "+tip)
		if r := i.tool(starts[0], i.candidateCall(starts[0], "Checked "+tip)); r.GetSubmitImportReview() == nil {
			t.Fatal(r)
		}
		i.endCandidateTurn(starts[0], 1, link.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
		for n := 0; n < 10 && i.rest(i.lead); n++ {
		}
		i.stage("handover")
	})
}
