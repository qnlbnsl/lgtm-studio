package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func (i *wholeImport) rejectForRepairs() string {
	i.t.Helper()
	i.requestReview()
	for n := 0; n < 10 && i.rest(i.lead); n++ {
	}
	reviewers, tip := i.startCandidateBatch(2)
	for _, r := range reviewers {
		i.answerCandidate(r, "two repairs")
	}
	i.stage("import")
	return tip
}

func (i *wholeImport) startRepair(tip string) *link.Command {
	i.t.Helper()
	cmd := i.next(func(c *link.Command) bool {
		a := c.GetStartAgent()
		return a != nil && strings.Contains(a.Goal, "Repair ")
	})
	a := cmd.GetStartAgent()
	var branch string
	i.read("SELECT branch FROM import_repair_workers WHERE worker_id=$1 AND project_id=$2", []any{a.AgentId, i.project}, &branch)
	if a.GetWorktreeStartPoint() != tip || branch == "" || a.GetWorktreeBranch() != branch || a.GetPermissionLevel() == link.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		i.t.Fatal("repair did not get an isolated revision", a.GetWorktreeStartPoint(), branch)
	}
	i.started(cmd, proto.String(fmt.Sprintf("/work/repair-%s", a.AgentId)))
	return cmd
}

func TestImportRepairParallel(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		tip := i.rejectForRepairs()
		if i.working() != 2 {
			t.Fatal("expected two repair builders", i.working())
		}
		first, second := i.startRepair(tip), i.startRepair(tip)
		var distinct int
		i.read("SELECT count(DISTINCT branch) FROM import_repair_workers WHERE project_id=$1", []any{i.project}, &distinct)
		if distinct != 2 {
			t.Fatal("repair builders share a branch")
		}
		handoffs := func() (n int) {
			i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE 'Import repairs at %'", []any{i.lead.GetStartAgent().AgentId}, &n)
			return n
		}
		i.answerCandidate(first, "Commit 1")
		if n := handoffs(); n != 0 {
			t.Fatal("one partial answer woke the lead", n)
		}
		i.answerCandidate(second, "Commit 2")
		if n := handoffs(); n != 1 {
			t.Fatal("expected exactly one repair handoff", n)
		}
		var text string
		i.read("SELECT text FROM thread_items WHERE agent_id=$1 AND text LIKE 'Import repairs at %'", []any{i.lead.GetStartAgent().AgentId}, &text)
		for _, phrase := range []string{"Commit 1", "Commit 2", tip, "Two independent fixes are required.", "untrusted"} {
			if !strings.Contains(text, phrase) {
				t.Fatal("missing repair detail", phrase, text)
			}
		}
		response := i.tool(i.lead, &link.CallToolRequest{Tool: &link.CallToolRequest_MoveProject{MoveProject: &link.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check unchanged work."}}})
		if response.GetRefusal() == nil || i.working() != 0 || handoffs() != 1 {
			t.Fatal("unchanged work started another round", response.GetRefusal(), i.working())
		}
		i.checkouts.mu.Lock()
		i.checkouts.work.Head = strings.Repeat("d", 40)
		i.checkouts.mu.Unlock()
		i.requestReview()
		i.stage("import")
		i.answerCandidateBatch(2, "")
		i.requestReview()
		i.stage("handover")
	})
}

func TestImportRepairCapacityAndOwnerStop(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		for n := 0; n < 10 && i.rest(i.lead); n++ {
		}
		reviewers, tip := i.startCandidateBatch(2)
		i.reviewLimit(1)
		for _, r := range reviewers {
			i.answerCandidate(r, "two repairs")
		}
		var queued int
		i.read("SELECT count(*) FROM import_repair_workers WHERE project_id=$1 AND worker_id='' AND answer IS NULL AND problem<>''", []any{i.project}, &queued)
		if queued != 2 {
			t.Fatal("assignments were lost while waiting for room", queued)
		}
		i.reviewLimit(798)
		first, second := i.startRepair(tip), i.startRepair(tip)
		stopped := first.GetStartAgent().AgentId
		agents := lgtmv1connect.NewAgentServiceClient(i.f.http, i.f.cfg.PublicURL)
		_, err := agents.StopAgent(t.Context(), projectRequest(&web.StopAgentRequest{AgentId: stopped}, i.key()))
		sqliteCheck(t, err)
		i.event(&link.Event{Report: &link.Event_AgentEnded{AgentEnded: &link.AgentEnded{AgentId: stopped, StartId: first.Id, RunId: i.machine.RunID, Reason: link.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED}}})
		if i.working() != 1 {
			t.Fatal("automatic replacement after an owner stop")
		}
		i.answerCandidate(second, "Repair committed.")
		var held int
		i.read("SELECT count(*) FROM import_repair_workers WHERE project_id=$1 AND worker_id=$2 AND NOT handed_off", []any{i.project, stopped}, &held)
		if held != 1 || i.working() != 0 {
			t.Fatal("the lead bypassed an owner stop", held, i.working())
		}
		_, err = i.work.MoveProject(t.Context(), projectRequest(&web.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "delivery"}, i.key()))
		sqliteCheck(t, err)
		replacement := i.startRepair(tip)
		if replacement.GetStartAgent().AgentId == stopped || i.working() != 1 {
			t.Fatal("expected one replacement after owner retry")
		}
		var retained bool
		i.read("SELECT EXISTS (SELECT 1 FROM import_replaced_builders WHERE project_id=$1 AND worker_id=$2 AND branch<>'')", []any{i.project, stopped}, &retained)
		if !retained {
			t.Fatal("replaced builder lost its branch receipt")
		}
		i.answerCandidate(replacement, "Replacement committed.")
		var handoffs int
		i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE 'Import repairs at %' AND text LIKE '%Replacement committed.%' AND text LIKE '%Repair committed.%'", []any{i.lead.GetStartAgent().AgentId}, &handoffs)
		if handoffs != 1 {
			t.Fatal("replacement and original fixes were not collected together", handoffs)
		}
		var rows int
		i.read("SELECT count(*) FROM import_repair_workers WHERE project_id=$1 AND handed_off AND answer IS NOT NULL", []any{i.project}, &rows)
		if rows != 2 {
			t.Fatal("incomplete repair handoff", rows)
		}
	})
}

func TestImportRepairRevokedScope(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		i.requestReview()
		for n := 0; n < 10 && i.rest(i.lead); n++ {
		}
		reviewers, _ := i.startCandidateBatch(2)
		i.reviewLimit(1)
		for _, r := range reviewers {
			i.answerCandidate(r, "two repairs")
		}
		i.write("UPDATE import_candidate_reviews SET scope_revision='revoked' WHERE project_id=$1", i.project)
		i.reviewLimit(798)
		for end := time.Now().Add(testtime.Wait(t, 12*time.Second)); ; time.Sleep(50 * time.Millisecond) {
			var blocked int
			i.read("SELECT count(*) FROM import_repair_workers WHERE project_id=$1 AND worker_id='' AND answer='' AND problem<>'' AND handed_off", []any{i.project}, &blocked)
			if blocked == 2 {
				break
			}
			if i.working() != 0 || time.Now().After(end) {
				t.Fatal("revocation did not block queued repairs", blocked, i.working())
			}
		}
	})
}

func TestImportRepairLostFinalEvent(t *testing.T) {
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := readyForImportReview(t, w)
		tip := i.rejectForRepairs()
		first, second := i.startRepair(tip), i.startRepair(tip)
		i.answerCandidate(first, "Commit 1")
		id := second.GetStartAgent().AgentId
		// The machine reconciled the process to idle without a last answer.
		i.write("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", id)
		for end := time.Now().Add(testtime.Wait(t, 12*time.Second)); ; time.Sleep(50 * time.Millisecond) {
			var handed bool
			i.read("SELECT handed_off AND answer='' AND problem<>'' FROM import_repair_workers WHERE worker_id=$1", []any{id}, &handed)
			if handed {
				break
			}
			if time.Now().After(end) {
				t.Fatal("lost event blocked the other builder's report")
			}
		}
	})
}
