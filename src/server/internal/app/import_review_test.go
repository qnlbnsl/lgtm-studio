package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"google.golang.org/protobuf/proto"
)

func (r *importRunner) checkAnswerReply(call *link.MachineCall, upload []byte, reply *link.CallReply) {
	op := call.GetCheckImportAnswer()
	var request link.ImportReviewSubmission
	sum := sha256.Sum256(upload)
	if call.Changes || call.CheckoutPath != "" || op.ProjectId == "" || op.Size != uint64(len(upload)) || !bytes.Equal(op.Sha256, sum[:]) || proto.Unmarshal(upload, &request) != nil || request.Answer.GetVerdict() == nil {
		r.t.Error("invalid submission")
		return
	}
	a := request.Answer
	status := &link.CheckedImportAnswer{Commit: request.Commit, Manifest: a.Verdict.Candidate}
	if len(request.PreviousReview) == 0 || a.Reviewer == "" || a.Assignment != a.Verdict.Assignment {
		r.t.Error("unbound verdict")
	}
	if a.Verdict.Approved == nil && a.Verdict.Unavailable == "" {
		status.Problem = "Set approved or explain the unavailable input."
	}
	reply.Result = &link.CallReply_CheckImportAnswer{CheckImportAnswer: status}
}

// Play the runner's two exchanges. The import test uses the real scheduling,
// agent lifecycle, server receipt checks and delivery code.
func (r *importRunner) reviewReply(op *link.ImportOperation, upload []byte, reply *link.CallReply) []byte {
	var request link.ImportReviewRequest
	if !importlimits.MatchesInventory(op, upload) || proto.Unmarshal(upload, &request) != nil || len(request.Outputs) == 0 {
		r.t.Error("invalid candidate request")
		return nil
	}
	r.checkouts.mu.Lock()
	tip := r.checkouts.work.Head
	r.checkouts.mu.Unlock()
	if request.Commit != tip {
		r.t.Error("candidate is not the setup commit")
	}
	for _, o := range request.Outputs {
		if strings.HasPrefix(o.Id, "submission-") || strings.HasPrefix(o.Id, "empty-") {
			if len(o.DependsOn) == 0 || o.Evidence["artifacts"] == "" {
				r.t.Error("scope receipt can outlive its artifacts")
			}
		}
		for _, path := range o.Files {
			if path == "" {
				r.t.Error("the review included an empty asset path")
			}
		}
	}
	status := &link.ImportReviewProgress{Commit: tip, Manifest: strings.Repeat("a", 64)}
	if r.overrideReply(&request, status) {
		// The receipt below is shared with ordinary reviews.
	} else if len(request.InterruptedAnswers) > 0 {
		if string(request.InterruptedReview) != "pending" || len(request.InterruptedAnswers) != 1 || fixtureVerdict(request.InterruptedAnswers[0]) != "first finding" || request.InterruptedAnswers[0].Assignment != "sources" {
			r.t.Error("wrong interrupted review")
		}
		status.Problem = "Resolve interrupted finding."
		status.Review = []byte("interrupted finding")
	} else if len(request.Answers) == 0 && string(request.PreviousReview) == "findings" {
		status.Problem = "Resolve independent findings. " + strings.Repeat("修正", 8000)
		status.Review = request.PreviousReview
	} else if len(request.Answers) == 0 {
		status.Review = []byte("pending")
		for _, area := range []string{"sources", "integration"} {
			status.Assignments = append(status.Assignments, &link.ImportReviewAssignment{Area: area, Reviewer: area, Id: area, Brief: "Inspect " + area + " at " + tip})
		}
	} else if len(request.Answers) == 2 && request.Answers[0].Reviewer != request.Answers[1].Reviewer {
		for _, answer := range request.Answers {
			if fixtureVerdict(answer) == "interrupted" {
				reply.Result = &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "Review unavailable"}}
				return nil
			}
			if fixtureVerdict(answer) == "many findings" {
				status.Problem = "Resolve independent findings. " + strings.Repeat("修正", 8000)
				status.Review = []byte("findings")
				continue
			}
			if answer.Stopped || fixtureVerdict(answer) == "unavailable" || fixtureVerdict(answer) == "malformed" || fixtureVerdict(answer) == "" {
				status.Problem = "An answer was unusable."
				if fixtureVerdict(answer) == "unavailable" {
					status.Problem = "The input is unavailable."
					status.ExplicitRetryRequired = true
				}
				status.Assignments = append(status.Assignments, &link.ImportReviewAssignment{Area: answer.Assignment, Reviewer: answer.Assignment, Id: answer.Assignment, Brief: "Inspect " + answer.Assignment + " at " + tip})
				continue
			}
			if !strings.Contains(fixtureVerdict(answer), "Checked "+tip) {
				r.t.Error("missing review answer")
			}
		}
		if string(status.Review) == "findings" {
			status.Problem = "Resolve independent findings. " + strings.Repeat("修正", 8000)
			status.Assignments = nil
		}
		if status.Problem == "" {
			status.Verdict = strings.Repeat("b", 64)
			status.Review = []byte("reviewed")
		}
	} else {
		r.t.Error("incomplete review")
	}
	data, err := proto.Marshal(status)
	if err != nil {
		r.t.Error(err)
	}
	sum := sha256.Sum256(data)
	reply.Result = &link.CallReply_PlanImport{PlanImport: &link.ImportReceipt{Operation: op, PlanSize: uint64(len(data)), PlanSha256: sum[:]}}
	return data
}

func (i *wholeImport) answerCandidateReview() {
	i.t.Helper()
	i.answerCandidateBatch(2, "")
}

func (i *wholeImport) startCandidateBatch(count int) ([]*link.Command, string) {
	i.t.Helper()
	i.stage("import")

	i.checkouts.mu.Lock()
	tip := i.checkouts.work.Head
	if i.checkouts.main.Head == tip {
		i.t.Fatal("delivery preceded review")
	}
	i.checkouts.mu.Unlock()
	next := func() *link.Command {
		return i.next(func(cmd *link.Command) bool {
			if cmd.GetStartAgent() == nil {
				return false
			}
			var active bool
			i.read("SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$1)", []any{cmd.GetStartAgent().AgentId}, &active)
			return active
		})
	}
	var starts []*link.Command
	for range count {
		starts = append(starts, next())
	}
	for j, start := range starts {
		if !strings.Contains(start.GetStartAgent().Goal, tip) || start.GetStartAgent().GetWorktreeStartPoint() != tip {
			i.t.Fatalf("reviewer received the wrong revision, start %q goal %q", start.GetStartAgent().GetWorktreeStartPoint(), start.GetStartAgent().Goal)
		}
		i.started(start, proto.String(fmt.Sprintf("/work/review-%d-%s", j, start.GetStartAgent().AgentId)))
	}
	return starts, tip
}

func (i *wholeImport) answerCandidateBatch(count int, malformed string) {
	i.t.Helper()
	starts, tip := i.startCandidateBatch(count)
	for _, start := range starts {
		agent := start.GetStartAgent()
		answer := "Checked " + tip
		if malformed == "many findings" || malformed == "interrupted" {
			answer = malformed
		}
		if agent.AgentId == malformed {
			answer = "malformed"
		}
		i.answerCandidate(start, answer)
	}
}

func fixtureVerdict(a *link.ImportReviewAnswer) string {
	v := a.GetVerdict()
	if len(v.GetFindings()) > 0 {
		return v.Findings[0].Detail
	}
	if len(v.GetChecks()) > 0 {
		return v.Checks[0].Detail
	}
	return v.GetUnavailable()
}

func (i *wholeImport) candidateCall(start *link.Command, answer string) *link.CallToolRequest {
	v := new(link.SubmitImportReviewRequest)
	i.read(`SELECT w.assignment_id,w.manifest,r.commit_id FROM import_review_workers w JOIN import_candidate_reviews r ON r.project_id=w.project_id WHERE w.worker_id=$1`, []any{start.GetStartAgent().AgentId}, &v.Assignment, &v.Candidate, &v.Commit)
	switch answer {
	case "unavailable", "missing":
		v.Unavailable = answer
	case "many findings", "two findings", "first finding":
		v.Approved = proto.Bool(false)
		v.Findings = []*link.ImportReviewFinding{{Output: "guide", Key: "gap", Detail: answer}}
	case "malformed":
	default:
		v.Approved = proto.Bool(true)
		v.Checks = []*link.ImportReviewCheck{{Output: "guide", Detail: answer}}
	}
	return &link.CallToolRequest{Tool: &link.CallToolRequest_SubmitImportReview{SubmitImportReview: v}}
}

func (i *wholeImport) answerCandidate(start *link.Command, answer string) {
	i.t.Helper()
	if answer != "partial response" && answer != "" && answer != "malformed" {
		if r := i.tool(start, i.candidateCall(start, answer)); r.GetSubmitImportReview() == nil {
			i.t.Fatal("review submission refused", r)
		}
	}
	i.endCandidateTurn(start, 1, link.TurnOutcome_TURN_OUTCOME_FINISHED)
	if answer == "malformed" {
		i.endCandidateTurn(start, 2, link.TurnOutcome_TURN_OUTCOME_FINISHED)
	}
}

func (i *wholeImport) endCandidateTurn(start *link.Command, turn uint64, outcome link.TurnOutcome) {
	i.t.Helper()
	agent := start.GetStartAgent()
	policy := agent.GetLaunchPolicy()
	i.event(&link.Event{Report: &link.Event_TurnEnded{TurnEnded: &link.TurnEnded{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: turn, Outcome: outcome,
		ObservedSelection: &web.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}}}})
}

// Make a second independent vendor available for the candidate reviewers.
func (i *wholeImport) reviewAccount() {
	i.t.Helper()
	account := projectTestID(i.t)
	desc := claudeDescription()
	desc.Models = []*web.HarnessModel{{Id: "gpt-6.1-sol", Label: "GPT", Efforts: desc.Models[0].Efforts}, {Id: "gpt-6-luna", Label: "GPT", Efforts: desc.Models[0].Efforts}}
	data, err := proto.Marshal(desc)
	sqliteCheck(i.t, err)
	i.write(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,revision,document_revision,renew_after_ms,added_at,secret_changed_at)
 SELECT $1,'codex','Review',2,'codex-acp','subscription',true,true,1,8,renew_after_ms,added_at,secret_changed_at FROM sign_ins WHERE id=$2`, account, claudeAccount)
	i.write(`INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description,preferred)
 VALUES ($1,'codex',$2,'works',8,8,$3,true)`, account, i.machine.ID, data)
	i.event(&link.Event{Report: &link.Event_HarnessesFound{HarnessesFound: &link.HarnessesFound{Harnesses: []*link.Harness{{Name: "claude", Version: proto.String("2.1.0")}, {Name: "codex", Version: proto.String("0.119.2")}}}}})
	choice, err := proto.Marshal(&web.HarnessChoice{Id: account, RunnerId: i.machine.ID, Harness: "codex", SignInId: &account, Result: &web.HarnessChoice_Description{Description: desc}})
	sqliteCheck(i.t, err)
	i.write("UPDATE harness_choices SET result=$2 WHERE machine_id=$1 AND harness='codex'", i.machine.ID, choice)
}

// A single available vendor still requires the owner's explicit permission
// for each assignment. A grant for another revision cannot unlock delivery.
func TestImportCandidateVendorPermission(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.define(skipPreviews)
		i.extras(web.ImportExtraChoice_TIMING_AS_YOU_GO, true)
		i.approved(i.delivers("The guide describes the repository."))
		i.build()
		move := func() {
			i.call(&link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check the candidate."}}})
		}
		move()
		i.stage("import")
		ask := func() string {
			return i.call(&link.CallToolRequest{Tool: &link.CallToolRequest_AskOwner{AskOwner: &link.AskOwnerRequest{
				Question: "Allow a single independent reviewer of the same vendor for this assignment?", SameVendorReview: true, ReviewedSubjectId: i.lead.GetStartAgent().AgentId,
			}}}).GetAskOwner().GetRequestId()
		}
		accept := func(id string) {
			_, err := i.requests.AnswerRequest(t.Context(), projectRequest(&web.AnswerRequestRequest{RequestId: id, Answer: &web.AnswerRequestRequest_Accept{Accept: true}}, i.key()))
			sqliteCheck(t, err)
		}
		id := ask()
		i.write("UPDATE import_candidate_reviews SET input_key='changed' WHERE project_id=$1", i.project)
		accept(id)
		var grants int
		i.read("SELECT count(*) FROM model_policy_grants", nil, &grants)
		if grants != 0 {
			t.Fatal("A stale assignment received permission.")
		}
		move()
		for j := 1; j <= 2; j++ {
			accept(ask())
			move()
			i.stage("import")
			i.read("SELECT count(*) FROM model_policy_grants WHERE consumed_resolution_id IS NOT NULL", nil, &grants)
			if grants != j {
				t.Fatalf("Got %d consumed permissions for %d separate assignments.", grants, j)
			}
		}
		i.answerCandidateReview()
		move()
		i.stage("handover")
	})
}

func TestImportReviewCanResumeAfterExhaustingAutomaticRetry(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.define(skipPreviews)
		i.extras(web.ImportExtraChoice_TIMING_AS_YOU_GO, true)
		i.approved(i.delivers("The guide describes the repository."))
		i.build()
		i.reviewAccount()
		retry := func() {
			t.Helper()
			i.call(&link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check the submitted import."}}})
		}
		i.write("UPDATE project_stages SET delivery_problem='Previous interruption' WHERE project_id=$1", i.project)
		retry()
		var previous string
		i.read("SELECT delivery_problem FROM project_stages WHERE project_id=$1", []any{i.project}, &previous)
		if previous != "" {
			t.Fatal("retry kept the previous delivery error", previous)
		}
		workers := func() (string, string, string) {
			var source, flow, problem string
			i.read(`SELECT s.worker_id,f.worker_id,r.problem FROM import_candidate_reviews r JOIN import_review_workers s ON s.project_id=r.project_id JOIN import_review_workers f ON f.project_id=r.project_id WHERE r.project_id=$1 AND s.area='sources' AND f.area='integration'`, []any{i.project}, &source, &flow, &problem)
			return source, flow, problem
		}
		source, flow, _ := workers()
		i.answerCandidateBatch(2, flow)
		retry()
		i.stage("import")
		s, second, p := workers()
		if s != source || second == flow || p != "" {
			t.Fatal("missing first automatic replacement", s, second, p)
		}
		i.answerCandidateBatch(1, second)
		retry()
		i.stage("import")
		if s, after, p := workers(); s != source || after != second || p == "" {
			t.Fatal("automatic retry did not stop at the limit", s, after, p)
		}
		retry()
		s, third, p := workers()
		if s != source || third == second || p != "" {
			t.Fatal("explicit retry did not replace just the failed reviewer", s, third, p)
		}
		i.answerCandidateBatch(1, "")
		retry()
		i.stage("handover")
	})
}

func TestCandidateAnswerSurvivesAutomaticDelivery(t *testing.T) {
	for _, scenario := range []string{"pause", "refresh", "many findings", "ended lead", "interrupted"} {
		t.Run(scenario, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := startWholeImport(t, w)
				i.mapped()
				i.define(skipPreviews)
				i.extras(web.ImportExtraChoice_TIMING_AS_YOU_GO, true)
				i.approved(i.delivers("The guide describes the repository."))
				i.build()
				i.reviewAccount()
				if scenario == "refresh" {
					i.write("UPDATE import_options SET refresh_base=$2 WHERE project_id=$1", i.project, i.head)
					for n := 0; n < 10; n++ {
						var sent bool
						i.read("SELECT EXISTS(SELECT 1 FROM thread_items WHERE agent_id=$1 AND text LIKE '%Reconcile the guide%')", []any{i.lead.GetStartAgent().AgentId}, &sent)
						if sent {
							break
						}
						i.rest(i.lead)
					}
				}
				i.call(&link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check the candidate."}}})
				for n := 0; n < 10 && i.rest(i.lead); n++ {
				}
				if scenario == "pause" {
					// Submit while the reviewers are working. A pause can
					// then arrive before their terminal events.
					starts, tip := i.startCandidateBatch(2)
					for _, start := range starts {
						if r := i.tool(start, i.candidateCall(start, "Checked "+tip)); r.GetSubmitImportReview() == nil {
							t.Fatal(r)
						}
					}
					_, err := i.f.web.PauseProject(t.Context(), projectRequest(&web.PauseProjectRequest{ProjectId: i.project}, i.key()))
					sqliteCheck(t, err)
					for _, start := range starts {
						i.endCandidateTurn(start, 1, link.TurnOutcome_TURN_OUTCOME_FINISHED)
					}
				} else {
					i.answerCandidateBatch(2, scenario)
				}
				var answers int
				i.read("SELECT count(*) FROM import_review_workers WHERE project_id=$1 AND answer IS NOT NULL", []any{i.project}, &answers)
				if answers != 2 {
					t.Fatal("lost answers", answers)
				}
				switch scenario {
				case "pause":
					i.stage("import")
				case "interrupted":
					var notices int
					i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE '%Automatic delivery stopped%'", []any{i.lead.GetStartAgent().AgentId}, &notices)
					if notices != 1 {
						t.Fatal("missing delivery failure notice", notices)
					}
					i.stage("import")
				case "many findings":
					var count int
					i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE 'Resolve independent%'", []any{i.lead.GetStartAgent().AgentId}, &count)
					if count != 1 {
						t.Fatal("missing findings", count)
					}
					// An unchanged submission cannot discard a finding or start more paid work.
					i.tool(i.lead, &link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Recheck the reported findings."}}})
					i.read("SELECT count(*) FROM import_review_workers WHERE project_id=$1 AND answer IS NOT NULL", []any{i.project}, &answers)
					if answers != 2 {
						t.Fatal("unchanged delivery replaced reviewers", answers)
					}
					i.stage("import")
					i.checkouts.mu.Lock()
					i.checkouts.work.Head = strings.Repeat("d", 40)
					i.checkouts.mu.Unlock()
					reply := i.tool(i.lead, &link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Recheck the reported findings."}}})
					if !strings.Contains(reply.GetRefusal().GetSentence(), "Resolve independent findings") {
						t.Fatal("An unrelated commit hid the rejection.")
					}
				case "refresh":
					i.stage("handover")
				case "ended lead":
					i.stage("handover")
					i.write("UPDATE project_stages SET phase_id='delivery',delivery_problem='Retry' WHERE project_id=$1", i.project)
					for n := 0; n < 10 && i.rest(i.lead); n++ {
					}
					i.event(&link.Event{Report: &link.Event_AgentEnded{AgentEnded: &link.AgentEnded{AgentId: i.lead.GetStartAgent().AgentId, StartId: i.lead.Id, RunId: i.machine.RunID, Reason: link.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED}}})
					_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "handover"}, i.key()))
					sqliteCheck(t, err)
					i.stage("handover")
				}
			})
		})
	}
}

func readyForImportReview(t *testing.T, w wholeServer) *wholeImport {
	t.Helper()
	i := startWholeImport(t, w)
	i.mapped()
	i.define(skipPreviews)
	i.extras(web.ImportExtraChoice_TIMING_AS_YOU_GO, true)
	i.approved(i.delivers("The guide describes the repository."))
	i.build()
	i.reviewAccount()
	return i
}

func (i *wholeImport) requestReview() {
	i.t.Helper()
	i.call(&link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check the candidate."}}})
}

func TestImportReviewUnavailable(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, tip := i.startCandidateBatch(2)
		i.answerCandidate(starts[0], "unavailable")
		i.answerCandidate(starts[1], "Checked "+tip)
		i.requestReview()
		var problem string
		var blocked bool
		i.read(`SELECT c.problem,EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$2)
 FROM import_candidate_reviews c WHERE c.project_id=$1`, []any{i.project, starts[0].GetStartAgent().AgentId}, &problem, &blocked)
		if !strings.Contains(problem, "unavailable") || !blocked {
			t.Fatal("an outage triggered automatic replacement", problem, blocked)
		}
		i.requestReview()
		retry, _ := i.startCandidateBatch(1)
		if !strings.Contains(retry[0].GetStartAgent().Goal, "unavailable") {
			t.Fatal("the replacement reviewer never learned why the first attempt failed")
		}
		i.answerCandidate(retry[0], "Checked "+tip)
		i.requestReview()
		i.stage("handover")
	})
}

func TestImportInterruptedCandidate(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		i.write(`UPDATE import_review_workers SET answer='{"findings":[{"output":"guide","key":"first","detail":"first finding"}]}' WHERE project_id=$1 AND area='sources'`, i.project)
		i.write("UPDATE import_candidate_reviews SET input_key='earlier' WHERE project_id=$1", i.project)
		i.requestReview()
		var problem string
		i.read("SELECT problem FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &problem)
		if problem != "Resolve interrupted finding." {
			t.Fatal("discarded an interrupted finding", problem)
		}
	})
}

// Only the owner can restart a stopped assignment. A finished answer survives.
func TestImportStoppedReviewerWaitsForExplicitRetry(t *testing.T) {
	for _, action := range []string{"stop", "cancel"} {
		t.Run(action, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				deliver := func() {
					i.requestReview()
					for n := 0; n < 10 && i.rest(i.lead); n++ {
					}
				}
				deliver()
				starts, tip := i.startCandidateBatch(2)
				stopped := starts[0].GetStartAgent().AgentId
				agents := lgtmv1connect.NewAgentServiceClient(i.f.http, i.f.cfg.PublicURL)
				if action == "cancel" {
					_, err := agents.CancelReply(t.Context(), projectRequest(&web.CancelReplyRequest{AgentId: stopped, Turn: 1}, i.key()))
					sqliteCheck(t, err)
					policy := starts[0].GetStartAgent().GetLaunchPolicy()
					i.event(&link.Event{Report: &link.Event_TurnEnded{TurnEnded: &link.TurnEnded{
						AgentId: stopped, StartId: starts[0].Id, RunId: i.machine.RunID, Turn: 1, Outcome: link.TurnOutcome_TURN_OUTCOME_CANCELLED,
						ObservedSelection: &web.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()},
					}}})
				} else {
					if _, err := agents.StopAgent(t.Context(), projectRequest(&web.StopAgentRequest{AgentId: stopped}, i.key())); err != nil {
						t.Fatal(err)
					}
					i.event(&link.Event{Report: &link.Event_AgentEnded{AgentEnded: &link.AgentEnded{AgentId: stopped, StartId: starts[0].Id, RunId: i.machine.RunID, Reason: link.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED}}})
				}
				agent := starts[1].GetStartAgent()
				i.answerCandidate(starts[1], "Checked "+tip)
				var wait string
				i.read("SELECT last_wait FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &wait)
				if !strings.Contains(wait, "stopped") {
					t.Fatal("the stopped reviewer left no explanation", wait)
				}
				var replacement int
				count := func() {
					i.read("SELECT count(*) FROM import_review_workers WHERE project_id=$1 AND worker_id<>$2 AND worker_id<>$3", []any{i.project, stopped, agent.AgentId}, &replacement)
				}
				count()
				if replacement != 0 {
					t.Fatal("owner stop was ignored")
				}
				deliver()
				count()
				if replacement != 0 {
					t.Fatal("the lead overrode the owner's stop")
				}
				_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
				sqliteCheck(t, err)
				count()
				if replacement != 1 {
					t.Fatal("explicit retry did not replace the stopped reviewer")
				}
				var kept bool
				i.read("SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$1 AND answer LIKE $2)", []any{agent.AgentId, "%Checked " + tip + "%"}, &kept)
				if !kept {
					t.Fatal("discarded the independent answer")
				}
			})
		})
	}
}

func TestImportReviewResumesWhenMachineHasRoom(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		limit := func(n uint32) {
			i.event(&link.Event{Report: &link.Event_Facts{Facts: &link.Facts{Os: "Fixture", Cores: 8, AgentLimit: n, Isolation: &link.Isolation{Kind: link.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: link.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}}}})
		}
		limit(1)
		i.requestReview()
		for n := 0; n < 10 && i.rest(i.lead); n++ {
		}
		var wait string
		i.read("SELECT last_wait FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &wait)
		if !strings.Contains(wait, "free reviewer place") || i.working() != 0 {
			t.Fatal("expected capacity hold", wait, i.working())
		}
		limit(798)
		for end := time.Now().Add(testtime.Wait(t, 12*time.Second)); i.working() == 0; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("a free reviewer place did not restart independent review")
			}
		}
		i.answerCandidateReview()
		i.stage("handover")
	})
}

func TestImportReviewTurnError(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, tip := i.startCandidateBatch(2)
		failed := starts[0].GetStartAgent()
		policy := failed.GetLaunchPolicy()
		i.event(&link.Event{Report: &link.Event_TurnEnded{TurnEnded: &link.TurnEnded{
			AgentId: failed.AgentId, StartId: starts[0].Id, RunId: i.machine.RunID, Turn: 1, Outcome: link.TurnOutcome_TURN_OUTCOME_FAILED,
			ObservedSelection: &web.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()},
		}}})
		var answered bool
		i.read("SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE worker_id=$1 AND answer='')", []any{failed.AgentId}, &answered)
		if !answered {
			t.Fatal("a failed reviewer turn left the assignment running")
		}
		i.answerCandidate(starts[1], "Checked "+tip)
		i.requestReview()
		i.answerCandidateBatch(1, "")
		i.requestReview()
		i.stage("handover")
	})
}

// The runner reports a rejection before asking for replacement workers.
// The owner still controls a stopped reviewer's assignment after a repair.
func TestImportReviewStopSurvivesFinding(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, _ := i.startCandidateBatch(2)
		i.write("UPDATE agents SET cancel_requested_turn=last_turn WHERE id=$1", starts[0].GetStartAgent().AgentId)
		i.answerCandidate(starts[0], "partial response")
		i.answerCandidate(starts[1], "many findings")
		i.requestReview()
		var review []byte
		i.read("SELECT review FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &review)
		if string(review) != "findings" {
			t.Fatal("the stopped assignment hid a finding")
		}
		i.write("UPDATE import_candidate_reviews SET input_key='earlier' WHERE project_id=$1", i.project)
		i.requestReview()
		var wait string
		i.read("SELECT last_wait FROM import_candidate_reviews WHERE project_id=$1", []any{i.project}, &wait)
		if !strings.Contains(wait, "stopped") {
			t.Fatal("a changed input bypassed the owner's stop", wait)
		}
		_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
		if err == nil || !strings.Contains(err.Error(), "Resolve independent findings") {
			t.Fatal("an owner retry cleared an unchanged finding", err)
		}
	})
}

// A late reply must reach the runner, even when another reviewer stopped
// silently. One owner retry replaces both when neither reported a finding.
func TestImportReviewSingleRetryForMixedStops(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		starts, _ := i.startCandidateBatch(2)
		i.write("UPDATE agents SET cancel_requested_turn=last_turn WHERE project_id=$1 AND role='reviewer'", i.project)
		i.answerCandidate(starts[0], "partial response")
		i.answerCandidate(starts[1], "")
		i.requestReview()
		_, err := i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
		sqliteCheck(t, err)
		var replacements int
		i.read("SELECT count(*) FROM import_review_workers WHERE project_id=$1 AND worker_id<>$2 AND worker_id<>$3", []any{i.project, starts[0].GetStartAgent().AgentId, starts[1].GetStartAgent().AgentId}, &replacements)
		if replacements != 2 {
			t.Fatal("one owner retry should replace both stopped workers", replacements)
		}
	})
}

func TestImportVerdictIndependentOfLead(t *testing.T) {
	for _, state := range []string{"stopped", "starting", "paused"} {
		t.Run(state, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				i.requestReview()
				for n := 0; n < 10 && i.rest(i.lead); n++ {
				}
				starts, _ := i.startCandidateBatch(2)
				if state == "paused" {
					_, err := w.web.PauseProject(t.Context(), projectRequest(&web.PauseProjectRequest{ProjectId: i.project}, i.key()))
					sqliteCheck(t, err)
				} else {
					i.write("UPDATE agents SET state=$2 WHERE id=$1", i.lead.GetStartAgent().AgentId, state)
				}
				if r := i.tool(starts[0], i.candidateCall(starts[0], "many findings")); r.GetSubmitImportReview() == nil {
					t.Fatal(r)
				}
				i.endCandidateTurn(starts[0], 1, link.TurnOutcome_TURN_OUTCOME_FINISHED)
				var saved string
				i.read("SELECT answer FROM import_review_workers WHERE worker_id=$1", []any{starts[0].GetStartAgent().AgentId}, &saved)
				if !strings.Contains(saved, "findings") {
					t.Fatalf("lost rejection: %q", saved)
				}
			})
		})
	}
}
