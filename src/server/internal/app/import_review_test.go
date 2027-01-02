package app

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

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
	if len(request.Answers) == 0 {
		for _, area := range []string{"sources", "integration"} {
			status.Assignments = append(status.Assignments, &link.ImportReviewAssignment{Area: area, Reviewer: area, Id: area, Brief: "Inspect " + area + " at " + tip})
		}
	} else if len(request.Answers) == 2 && request.Answers[0].Reviewer != request.Answers[1].Reviewer {
		for _, answer := range request.Answers {
			if answer.Text == "interrupted" {
				reply.Result = &link.CallReply_Error{Error: &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "Review unavailable"}}
				return nil
			}
			if answer.Text == "many findings" {
				status.Problem = "Resolve independent findings. " + strings.Repeat("修正", 8000)
				status.Review = []byte("findings")
				continue
			}
			if answer.Text == "malformed" {
				status.Problem = "An answer was unusable."
				status.Assignments = append(status.Assignments, &link.ImportReviewAssignment{Area: answer.Assignment, Reviewer: answer.Assignment, Id: answer.Assignment, Brief: "Inspect " + answer.Assignment + " at " + tip})
				continue
			}
			if !strings.Contains(answer.Text, "Checked "+tip) {
				r.t.Error("missing review answer")
			}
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

func (i *wholeImport) answerCandidateBatch(count int, malformed string) {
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
	for _, start := range starts {
		agent := start.GetStartAgent()
		answer := "Checked " + tip
		if malformed == "many findings" || malformed == "interrupted" {
			answer = malformed
		}
		if agent.AgentId == malformed {
			answer = "malformed"
		}
		i.event(&link.Event{Report: &link.Event_ThreadOutput{ThreadOutput: &link.ThreadOutput{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: 1, ItemId: projectTestID(i.t),
			Kind: link.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT, Part: &link.ThreadOutput_Text{Text: &link.OutputText{Text: answer}}}}})
		policy := agent.GetLaunchPolicy()
		i.event(&link.Event{Report: &link.Event_TurnEnded{TurnEnded: &link.TurnEnded{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: 1,
			Outcome: link.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: &web.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}}}})
	}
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
					_, err := i.f.web.PauseProject(t.Context(), projectRequest(&web.PauseProjectRequest{ProjectId: i.project}, i.key()))
					sqliteCheck(t, err)
				}
				i.answerCandidateBatch(2, scenario)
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
