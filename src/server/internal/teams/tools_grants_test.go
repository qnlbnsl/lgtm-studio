package teams_test

import (
	"context"
	"fmt"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// fakeAsker stands in for the Requests part's ask_owner.
type fakeAsker struct{ asked []string }

func (a *fakeAsker) AskOwner(_ context.Context, _ *store.Tx, machineID, agentID string, req *linkv1.AskOwnerRequest) (*linkv1.AskOwnerResult, error) {
	a.asked = append(a.asked, agentID+": "+req.GetQuestion())
	return &linkv1.AskOwnerResult{RequestId: "request-1"}, nil
}

// Stage 2, part 9, sprint I: the grants of a project in the lead's tools. A lead whose project
// asks for the grant to plan, and has not got it, is refused plan_sprint and the start of a team
// lead with GRANT_NEEDED. A grant that the project does not allow refuses the start of a worker
// with GRANT_DENIED. Once the owner granted it, the lead plans. ask_owner reaches the Requests
// part for every agent with tools.
func TestLeadGrantsInTools(t *testing.T) {
	t.Parallel()
	workers := &fakeWorkers{delivered: agents.DeliveredMessage{Turn: 3, Item: 3}}
	f := newBoardToolsFixture(t, workers)
	grants := map[webv1.LeadGrantKind]projects.LeadGrantState{
		webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN:       {Setting: webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK},
		webv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK: {Setting: webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED},
	}
	f.part.SetLeadGrants(func(_ context.Context, _ machines.Querier, projectID string, kind webv1.LeadGrantKind) (projects.LeadGrantState, error) {
		if projectID != "p1" {
			t.Errorf("The grant was read for the project %q, want p1.", projectID)
		}
		return grants[kind], nil
	})
	asker := &fakeAsker{}
	f.part.SetRequests(asker)

	calls := 0
	call := func(agentID string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		calls++
		req := boardCall(agentID, fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x900+calls), tool)
		if ask, ok := tool.(*linkv1.AskOwnerRequest); ok {
			req.Tool = &linkv1.CallToolRequest_AskOwner{AskOwner: ask}
		}
		reply, err := f.call(t, req)
		if err != nil {
			t.Fatalf("The call %T failed: %v", tool, err)
		}
		return reply
	}
	plan := &linkv1.PlanSprintRequest{Name: "Parser", Goal: "Parse the files."}
	if kind := call(testLead, plan).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_NEEDED {
		t.Errorf("plan_sprint without the grant returned the refusal %v, want GRANT_NEEDED.", kind)
	}
	teamLead := &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Harness: "claude", SprintId: proto.String("sprint-1")}
	if kind := call(testLead, teamLead).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_NEEDED {
		t.Errorf("Starting a team lead without the grant to plan returned the refusal %v, want GRANT_NEEDED.", kind)
	}
	builder := &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude", Task: "Build it."}
	if kind := call(testLead, builder).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_DENIED {
		t.Errorf("Starting a worker that the project does not allow returned the refusal %v, want GRANT_DENIED.", kind)
	}

	grants[webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN] = projects.LeadGrantState{Setting: webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK, Granted: true}
	if reply := call(testLead, plan); reply.GetRefusal() != nil || reply.GetPlanSprint().GetSprintId() == "" {
		t.Errorf("plan_sprint with the owner's grant returned %v.", reply)
	}

	asked := call(testLead, &linkv1.AskOwnerRequest{Question: "May I start a builder?", Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK})
	if asked.GetAskOwner().GetRequestId() != "request-1" || len(asker.asked) != 1 || asker.asked[0] != testLead+": May I start a builder?" {
		t.Errorf("ask_owner returned %v and reached the Requests part as %v.", asked, asker.asked)
	}
}
